; The per-user setup program's hooks (`bundle.windows.nsis.installerHooks`), which Tauri's NSIS
; template (tauri-bundler 2.10.4, installer.nsi) includes before its pages and inserts into its
; Install and Uninstall sections.
;
; - Setup asks what to set up on a page of its own (Start menu shortcut, open at sign-in, keep
;   pluxy running in the background); nothing but the Start menu shortcut is on by default. A silent
;   or passive setup takes the same choices from `/NS` (no shortcut), `/DESKTOP`, `/SIGNIN` and
;   `/BACKGROUND`. The background choice is a file the app reads once it runs its own pluxy
;   (`install-choices.json` in its local data folder).
; - Before installing and before uninstalling, when the app or a program of its install folder
;   runs: the app is asked to quit (`--quit-running`, which waits until it has stopped its pluxy
;   and tools in order), after a question when the setup is not silent. The template's own check
;   would end it by force (RmShutdown) without asking in silent and passive modes. What still runs
;   afterwards (`pluxy.exe` or a program an interrupted update left aside, `.pluxy-old-*.exe`, which
;   the app does not own) refuses the setup, as does a Restart Manager that cannot answer.
;   shortcut: nothing holds the app from starting between this check and the template's own one
;   right after it, which closes an app started in that moment by force in silent and passive
;   modes (the uninstall then goes on as usual). Upgrade with a lock the app takes as it starts,
;   if that moment matters.
; - Before uninstalling, unless the uninstaller runs for an update (/UPDATE): the app, started with
;   `--remove-pluxy`, runs `pluxy uninstall` (which puts the coding tools back and removes the
;   background service), removes the kept keys, stops what it started and deletes its data and
;   caches. It keeps the
;   sign-ins and settings (`core\` and `connection.json`) when the "Delete the application data"
;   box on the confirm page is not ticked; a silent or passive uninstall deletes them unless it is
;   given `/KEEPDATA`. `/APPREMOVED` says the app did the first part itself already.
; - Then, once that check passed and before the template's own deletes: what the app itself leaves
;   in the install folder is removed, which the uninstaller does not know:
;   every `.pluxy-*` entry (an update's staging folder and the parts it set aside), `bundled\`,
;   `app-tools\` and `pluxy.exe`. Removed first, so the template's removal of the folders it knows
;   finds them gone and never asks Windows to delete one at the next restart (its
;   `RMDir /REBOOTOK` of a folder that still holds a file would). Nothing is removed through a link: each entry's attributes
;   are read before it is removed, and a link or junction is removed itself and never entered
;   (NSIS's own `RMDir /r` enters a junction and empties what it points to). The walk enters real
;   folders at most 32 deep (PLUXY_DEEPEST) and leaves anything deeper where it is. The app's own
;   login item goes too: the `Run` value named with the app's identifier and Task Manager's value
;   of that name under `StartupApproved\Run`, only when the `Run` value is exactly this install's
;   command (`"<folder>\<program>.exe" --autostart`).
; - After uninstalling, unless for an update: the setup's record of the install folder under
;   `HKCU\Software\<publisher>\<product>`, which the template keeps unless the data box is ticked.

!include nsDialogs.nsh

!define MUI_FINISHPAGE_SHOWREADME_NOTCHECKED

!define /ifndef ERROR_MORE_DATA 234
!define /ifndef PLUXY_RUN_KEY "Software\Microsoft\Windows\CurrentVersion\Run"
!define /ifndef PLUXY_APPROVED_KEY "Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run"
!define /ifndef PLUXY_DEEPEST 32

Var PluxyStartMenu
Var PluxySignIn
Var PluxyBackground
Var PluxyPath
Var PluxyStartMenuBox
Var PluxySignInBox
Var PluxyBackgroundBox
Var PluxyPathBox
Var PluxyWasRunning

!macroundef MUI_PAGE_DIRECTORY
!macro MUI_PAGE_DIRECTORY
  !verbose push
  !verbose ${MUI_VERBOSE}
  !insertmacro MUI_PAGE_INIT
  !insertmacro MUI_PAGEDECLARATION_DIRECTORY
  !verbose pop
  Page custom PluxyChoicesPage PluxyChoicesLeave
!macroend

Function PluxyChoicesPage
  ${GetOptions} $CMDLINE "/P" $R0
  ${IfNot} ${Errors}
    Abort
  ${EndIf}
  ${GetOptions} $CMDLINE "/UPDATE" $R0
  ${IfNot} ${Errors}
    Abort
  ${EndIf}
  !insertmacro MUI_HEADER_TEXT "Choose what to set up" "None of this is needed to use pluxy, and each can be changed later."
  nsDialogs::Create 1018
  Pop $R0
  ${If} $R0 == error
    Abort
  ${EndIf}
  ${NSD_CreateLabel} 0 0 100% 20u "pluxy starts nothing by itself unless you tick it here."
  Pop $R0
  ${NSD_CreateCheckbox} 0 28u 100% 12u "Add pluxy to the Start menu"
  Pop $PluxyStartMenuBox
  ${If} $PluxyStartMenu != 0
    ${NSD_Check} $PluxyStartMenuBox
  ${EndIf}
  ${NSD_CreateCheckbox} 0 46u 100% 12u "Open pluxy when I sign in to Windows"
  Pop $PluxySignInBox
  ${If} $PluxySignIn == 1
    ${NSD_Check} $PluxySignInBox
  ${EndIf}
  ${NSD_CreateCheckbox} 0 64u 100% 18u "Keep pluxy running in the background, so my coding tools work with the app closed"
  Pop $PluxyBackgroundBox
  ${If} $PluxyBackground == 1
    ${NSD_Check} $PluxyBackgroundBox
  ${EndIf}
  ${NSD_CreateCheckbox} 0 86u 100% 18u "Add pluxy to my PATH, so the pluxy command works in terminals"
  Pop $PluxyPathBox
  ${If} $PluxyPath == 1
    ${NSD_Check} $PluxyPathBox
  ${EndIf}
  nsDialogs::Show
FunctionEnd

Function PluxyChoicesLeave
  ${NSD_GetState} $PluxyStartMenuBox $PluxyStartMenu
  ${NSD_GetState} $PluxySignInBox $PluxySignIn
  ${NSD_GetState} $PluxyBackgroundBox $PluxyBackground
  ${NSD_GetState} $PluxyPathBox $PluxyPath
FunctionEnd

; Registers path with the Restart Manager session handle when the file exists. Sets $R9 to why
; the check cannot go on when Restart Manager refuses it.
!macro PLUXY_REGISTER handle path
  ${If} ${FileExists} "${path}"
  ${AndIf} $R9 == ""
    !insertmacro RestartManager_RegisterFile ${handle} "${path}"
    ${If} $0 <> 0
      StrCpy $R9 "Could not check whether ${PRODUCTNAME} is running from $INSTDIR: Restart Manager refused ${path} ($0)."
    ${EndIf}
  ${EndIf}
!macroend

; Sets $R9 to "" when no program of the app's in $INSTDIR runs, else to what runs or why that
; cannot be told.
!macro PLUXY_FIND_RUNNING
  StrCpy $R9 ""
  ${If} ${FileExists} "$INSTDIR\${MAINBINARYNAME}.exe"
  ${OrIf} ${FileExists} "$INSTDIR\pluxy.exe"
  ${OrIf} ${FileExists} "$INSTDIR\.pluxy-old-*.exe"
    !insertmacro RestartManager_StartSession $R8
    ${If} $R8 == ""
      StrCpy $R9 "Could not check whether ${PRODUCTNAME} is running from $INSTDIR: Restart Manager did not start a session."
    ${Else}
      !insertmacro PLUXY_REGISTER $R8 "$INSTDIR\${MAINBINARYNAME}.exe"
      !insertmacro PLUXY_REGISTER $R8 "$INSTDIR\pluxy.exe"
      StrCpy $R5 0
      FindFirst $R7 $R6 "$INSTDIR\.pluxy-old-*.exe"
      ${DoWhile} $R6 != ""
        ${If} $R5 >= 64
          ${Break}
        ${EndIf}
        !insertmacro PLUXY_REGISTER $R8 "$INSTDIR\$R6"
        IntOp $R5 $R5 + 1
        FindNext $R7 $R6
      ${Loop}
      FindClose $R7
      ${If} $R9 == ""
        System::Call 'RSTRTMGR::RmGetList(p R8, *i .r1, *i .r2, p 0, *i .r3) i .r0'
        ${If} $0 = ${ERROR_MORE_DATA}
          StrCpy $R9 "${PRODUCTNAME} is running from $INSTDIR."
        ${ElseIf} $0 <> 0
          StrCpy $R9 "Could not check whether ${PRODUCTNAME} is running from $INSTDIR: Restart Manager could not list its processes ($0)."
        ${EndIf}
      ${EndIf}
      !insertmacro RestartManager_EndSession $R8
    ${EndIf}
  ${EndIf}
!macroend

!macro PLUXY_SAY text
  ${If} ${Silent}
  ${OrIf} $PassiveMode = 1
    System::Call 'kernel32::GetStdHandle(i -11) i .r0'
    ${If} $0 = 0
    ${OrIf} $0 = -1
      System::Call 'kernel32::AttachConsole(i -1) i .r1'
      System::Call 'kernel32::GetStdHandle(i -11) i .r0'
    ${EndIf}
    ${If} $0 <> 0
    ${AndIf} $0 <> -1
      FileWrite $0 "${text}$\r$\n"
    ${EndIf}
  ${Else}
    MessageBox MB_OK|MB_ICONSTOP "${text}"
  ${EndIf}
!macroend

!macro PLUXY_CLOSE_APP_OR_REFUSE again
  !insertmacro PLUXY_FIND_RUNNING
  ${If} $R9 != ""
  ${AndIf} ${FileExists} "$INSTDIR\${MAINBINARYNAME}.exe"
    StrCpy $R4 1
    ${IfNot} ${Silent}
    ${AndIf} $PassiveMode <> 1
      MessageBox MB_YESNO|MB_ICONQUESTION "${PRODUCTNAME} is running from $INSTDIR. Close it to go on? Closing it stops pluxy, and your coding tools stop getting answers, unless pluxy runs in the background." IDYES +2
      StrCpy $R4 0
    ${EndIf}
    ${If} $R4 = 1
      DetailPrint "Closing ${PRODUCTNAME}"
      ExecWait '"$INSTDIR\${MAINBINARYNAME}.exe" --quit-running' $R4
      StrCpy $R3 0
      ${Do}
        !insertmacro PLUXY_FIND_RUNNING
        ${If} $R9 == ""
        ${OrIf} $R3 >= 20
          ${Break}
        ${EndIf}
        Sleep 250
        IntOp $R3 $R3 + 1
      ${Loop}
      ${If} $R9 == ""
        StrCpy $PluxyWasRunning 1
      ${EndIf}
    ${EndIf}
  ${EndIf}
  ${If} $R9 != ""
    StrCpy $R9 "$R9 Quit ${PRODUCTNAME} (tray > Quit), and run ${again} again."
    !insertmacro PLUXY_SAY "$R9"
    SetErrorLevel 2
    Abort "$R9"
  ${EndIf}
!macroend

Var PluxyDepth

; Removes the path on the stack: a link or junction itself, a folder with what is in it (each
; entry the same way, so no link inside is entered either), or a file. Nothing when the path does
; not exist. Below PLUXY_DEEPEST real folders it stops descending; what is left there stays.
!macro PLUXY_DEFINE_REMOVE prefix
Function ${prefix}PluxyRemove
  Exch $R0
  Push $R1
  Push $R2
  Push $R3
  Push $0
  Push $1
  ; shortcut: the attributes are read here and the folder is listed below by name, so a process
  ; of the same user could swap a folder for a junction in between and have the walk enter it. It
  ; gains nothing it could not delete itself. Upgrade by opening the folder once
  ; (FILE_FLAG_OPEN_REPARSE_POINT), checking that handle and listing through it.
  System::Call 'kernel32::GetFileAttributesW(ws) i .r0' "$R0"
  ${If} $0 <> -1
    IntOp $1 $0 & 0x400 ; FILE_ATTRIBUTE_REPARSE_POINT
    IntOp $0 $0 & 0x10 ; FILE_ATTRIBUTE_DIRECTORY
    ${If} $1 <> 0
      ; The link itself: RemoveDirectory and DeleteFile remove a link, not what it points to.
      ${If} $0 <> 0
        RMDir "$R0"
      ${Else}
        Delete "$R0"
      ${EndIf}
    ${ElseIf} $0 <> 0
      ${If} $PluxyDepth < ${PLUXY_DEEPEST}
        IntOp $PluxyDepth $PluxyDepth + 1
        FindFirst $R1 $R2 "$R0\*"
        ${DoWhile} $R2 != ""
          ${If} $R2 != "."
          ${AndIf} $R2 != ".."
            Push "$R0\$R2"
            Call ${prefix}PluxyRemove
          ${EndIf}
          FindNext $R1 $R2
        ${Loop}
        FindClose $R1
        IntOp $PluxyDepth $PluxyDepth - 1
      ${EndIf}
      RMDir "$R0"
    ${Else}
      Delete "$R0"
    ${EndIf}
  ${EndIf}
  Pop $1
  Pop $0
  Pop $R3
  Pop $R2
  Pop $R1
  Pop $R0
FunctionEnd
!macroend

!insertmacro PLUXY_DEFINE_REMOVE ""
!insertmacro PLUXY_DEFINE_REMOVE "un."

!macro PLUXY_CLEAR_BEFORE_INSTALL
  StrCpy $PluxyDepth 0
  FindFirst $R7 $R6 "$INSTDIR\.pluxy-*"
  ${DoWhile} $R6 != ""
    Push "$INSTDIR\$R6"
    Call PluxyRemove
    FindNext $R7 $R6
  ${Loop}
  FindClose $R7
  Push "$INSTDIR\bundled"
  Call PluxyRemove
  Push "$INSTDIR\app-tools"
  Call PluxyRemove
!macroend

; What the app leaves in $INSTDIR, and its login item (see the top of this file). The template
; removes the folder once it has removed its own files.
!macro PLUXY_REMOVE_OWN
  StrCpy $PluxyDepth 0
  ; Each .pluxy-* entry, removed as the listing goes, as NSIS's own RMDir /r does; one that cannot
  ; be removed is passed over.
  FindFirst $R7 $R6 "$INSTDIR\.pluxy-*"
  ${DoWhile} $R6 != ""
    Push "$INSTDIR\$R6"
    Call un.PluxyRemove
    FindNext $R7 $R6
  ${Loop}
  FindClose $R7
  Push "$INSTDIR\bundled"
  Call un.PluxyRemove
  Push "$INSTDIR\app-tools"
  Call un.PluxyRemove
  Push "$INSTDIR\pluxy.exe"
  Call un.PluxyRemove
  ${If} $UpdateMode <> 1
    ReadRegStr $R6 HKCU "${PLUXY_RUN_KEY}" "${BUNDLEID}"
    ${If} $R6 == '"$INSTDIR\${MAINBINARYNAME}.exe" --autostart'
      DeleteRegValue HKCU "${PLUXY_RUN_KEY}" "${BUNDLEID}"
      DeleteRegValue HKCU "${PLUXY_APPROVED_KEY}" "${BUNDLEID}"
    ${EndIf}
  ${EndIf}
!macroend

!macro PLUXY_REMOVE_EVERYTHING
  ${If} $UpdateMode <> 1
  ${AndIf} ${FileExists} "$INSTDIR\${MAINBINARYNAME}.exe"
    StrCpy $R5 "--remove-pluxy"
    ${GetOptions} $CMDLINE "/APPREMOVED" $R0
    ${IfNot} ${Errors}
      StrCpy $R5 "$R5 --data-only"
    ${EndIf}
    ${If} ${Silent}
    ${OrIf} $PassiveMode = 1
      ${GetOptions} $CMDLINE "/KEEPDATA" $R0
      ${IfNot} ${Errors}
        StrCpy $R5 "$R5 --keep-sign-ins"
      ${Else}
        StrCpy $DeleteAppDataCheckboxState 1
      ${EndIf}
    ${ElseIf} $DeleteAppDataCheckboxState <> 1
      StrCpy $R5 "$R5 --keep-sign-ins"
    ${EndIf}
    DetailPrint "Removing ${PRODUCTNAME}'s connections, background service and data"
    ExecWait '"$INSTDIR\${MAINBINARYNAME}.exe" $R5' $R4
    ${If} $R4 <> 0
      !insertmacro PLUXY_SAY "Some of ${PRODUCTNAME}'s connections or data could not be removed. What was left is listed in $TEMP\${BUNDLEID}-removal.txt."
    ${EndIf}
  ${EndIf}
!macroend

!macro PLUXY_APPLY_CHOICES
  ${If} $UpdateMode <> 1
    ${If} $PluxySignIn == ""
      ${GetOptions} $CMDLINE "/SIGNIN" $R0
      ${IfNot} ${Errors}
        StrCpy $PluxySignIn 1
      ${EndIf}
    ${EndIf}
    ${If} $PluxySignIn == 1
      WriteRegStr HKCU "${PLUXY_RUN_KEY}" "${BUNDLEID}" '"$INSTDIR\${MAINBINARYNAME}.exe" --autostart'
      DeleteRegValue HKCU "${PLUXY_APPROVED_KEY}" "${BUNDLEID}"
    ${EndIf}
    ${If} $PluxyBackground == ""
      ${GetOptions} $CMDLINE "/BACKGROUND" $R0
      ${IfNot} ${Errors}
        StrCpy $PluxyBackground 1
      ${EndIf}
    ${EndIf}
    ${If} $PluxyBackground == 1
      CreateDirectory "$LOCALAPPDATA\${BUNDLEID}"
      FileOpen $R0 "$LOCALAPPDATA\${BUNDLEID}\install-choices.json" w
      FileWrite $R0 '{"keep_running":true}'
      FileClose $R0
    ${EndIf}
    ${If} $PluxyPath == ""
      ${GetOptions} $CMDLINE "/ADDPATH" $R0
      ${IfNot} ${Errors}
        StrCpy $PluxyPath 1
      ${EndIf}
    ${EndIf}
    ${If} $PluxyPath == 1
      DetailPrint "Adding ${PRODUCTNAME} to PATH"
      ExecWait '"$INSTDIR\${MAINBINARYNAME}.exe" --add-to-path' $R4
    ${EndIf}
    ${If} $PluxyStartMenu == 0
      !insertmacro IsShortcutTarget "$SMPROGRAMS\${PRODUCTNAME}.lnk" "$INSTDIR\${MAINBINARYNAME}.exe"
      Pop $R0
      ${If} $R0 = 1
        !insertmacro UnpinShortcut "$SMPROGRAMS\${PRODUCTNAME}.lnk"
        Delete "$SMPROGRAMS\${PRODUCTNAME}.lnk"
      ${EndIf}
    ${EndIf}
    ${If} ${Silent}
    ${OrIf} $PassiveMode = 1
      ${GetOptions} $CMDLINE "/DESKTOP" $R0
      ${If} ${Errors}
        !insertmacro IsShortcutTarget "$DESKTOP\${PRODUCTNAME}.lnk" "$INSTDIR\${MAINBINARYNAME}.exe"
        Pop $R0
        ${If} $R0 = 1
          !insertmacro UnpinShortcut "$DESKTOP\${PRODUCTNAME}.lnk"
          Delete "$DESKTOP\${PRODUCTNAME}.lnk"
        ${EndIf}
      ${EndIf}
    ${EndIf}
  ${EndIf}
!macroend

!macro NSIS_HOOK_PREINSTALL
  StrCpy $PluxyWasRunning 0
  !insertmacro PLUXY_CLOSE_APP_OR_REFUSE "the setup"
  !insertmacro PLUXY_CLEAR_BEFORE_INSTALL
!macroend

!macro NSIS_HOOK_POSTINSTALL
  !insertmacro PLUXY_APPLY_CHOICES
  ${If} $PluxyWasRunning = 1
    ${If} ${Silent}
    ${OrIf} $PassiveMode = 1
      ${GetOptions} $CMDLINE "/R" $R0
      ${If} ${Errors}
        ${GetOptions} $CMDLINE "/NORESTART" $R0
        ${If} ${Errors}
          nsis_tauri_utils::RunAsUser "$INSTDIR\${MAINBINARYNAME}.exe" ""
        ${EndIf}
      ${EndIf}
    ${EndIf}
  ${EndIf}
  !ifdef PLUXY_UNINSTALLER_COPY
    !uninstfinalize 'cmd.exe /d /c copy /y "%1" "${PLUXY_UNINSTALLER_COPY}" >nul'
  !endif
!macroend

!macro NSIS_HOOK_PREUNINSTALL
  !insertmacro PLUXY_CLOSE_APP_OR_REFUSE "the uninstaller"
  !insertmacro PLUXY_REMOVE_EVERYTHING
  !insertmacro PLUXY_REMOVE_OWN
!macroend

!macro NSIS_HOOK_POSTUNINSTALL
  ${If} $UpdateMode <> 1
    DeleteRegKey SHCTX "${MANUPRODUCTKEY}"
    DeleteRegKey /ifempty SHCTX "${MANUKEY}"
  ${EndIf}
!macroend
