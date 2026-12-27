import { strings } from "../strings";

export const configText = strings("config", {
  tryAgain: "Try again",
  cancel: "Cancel",

  restartNow: "Restart pluxy now",
  restarting: "Restarting…",
  restartRefused: "pluxy refused to restart (HTTP {status}).",
  restartNoAnswer: "pluxy has not answered since it was asked to restart. Check that it is running.",
  listenWaits: "Saved. Until pluxy restarts, it answers at {now}.",
  tlsWaits: "Saved. Until pluxy restarts, it answers over {now}.",
  managedOnHome: "Managed on your home {home}. Change it there.",
  jsonOnly:
    "Your settings file is a CLIProxyAPI config.yaml, which has no place for this. pluxy keeps it in its own config.json.",
  listenNeedsRemote: "Other computers cannot sign in until Let other computers manage pluxy is on.",
  listenInvalid:
    "That is not an address and a port. Type them with a colon between, such as 0.0.0.0:7589 or 127.0.0.1:7589.",
  proxySaved:
    "Saved with a password. It stays while the address stays as it is; a new address needs its own user name and password.",
  proxyNeedsLogin:
    "The saved password belongs to the old address. Type the new address with its user name and password, such as socks5://user:pass@host:1080. For a proxy with no password, empty the field and save first.",
  noAnswerRow: "pluxy did not answer, so this may or may not be saved. Press Enter to send it again.",
  noAnswerList: "pluxy did not answer, so this may or may not be saved. Press Save to send it again.",
  fixFileFirst: "Fix the settings file first.",
  loadingSettings: "Loading settings…",
  settingsFailed: "Could not read pluxy's settings",

  draftBroken:
    "Saving is paused. The file on disk has a mistake ({error}). Fix it on the computer pluxy runs on, then press Try again.",
  fileBroken:
    "pluxy's settings file has a mistake, so it cannot be shown or changed here: {error}. pluxy keeps working with the settings it read before. Fix the file by hand on the computer pluxy runs on, then press Try again.",
  notInUse:
    "pluxy is not using the latest version of its settings file: {error}. It keeps working with the version before.",

  covered: "Names are hidden, and this file and its history have the real ones.",
  uncover: "Show the file",
  loadingFile: "Loading the settings file…",
  fileFailed: "Could not read the settings file",
  hint: "Passwords and keys show as placeholders. Leave a placeholder as it is to keep what it stands for.",
  json: "JSON",
  yaml: "YAML",
  lines: { one: "{count} line", other: "{count} lines" },
  edited: "Edited",
  reformatted:
    "The file on disk is all on one line. It is shown and saved indented, one setting per line; nothing else in it changes.",
  editor: "Settings file",
  find: "Find in file",
  previous: "Previous",
  next: "Next",
  matches: "{current} of {count}",
  noMatches: "No matches",
  found: "{count} found",
  check: "Check for mistakes",
  noMistakes: "No mistakes found.",
  mistake: "There is a mistake: {error}",
  mistakeEmpty: "There is a mistake in the file.",
  reviewSave: "Review and save",
  refresh: "Refresh",
  discardEdits: "Discard edits",
  review: "Review changes",
  removed: "Removed",
  added: "Added",
  save: "Save",
  saved: "Saved.",
  conflict: "The file changed while you were editing. Copy your edits, press Refresh, and make them again.",
  changedElsewhere:
    "This was changed somewhere else while you were editing, so your change was not saved. It now shows the saved value; change it again if you still want yours.",
  refreshQuestion: "Discard your edits and refresh the file?",
  leaveQuestion: "You have edits that are not saved. Leave and lose them?",
  leave: "Leave",
  stay: "Stay",
  history: "History",
  historyAbout:
    "The last versions of this file, of each signed-in account's settings and of the appearance, whoever changed them. Restoring one keeps the client keys, the management key and every account's sign-in, keys and other secrets as they are now.",
  historyEmpty: "No changes are kept yet.",
  historyFailed: "Could not read the history: {error}",
  historyChangedLabel: "Sections changed:",
  historyLoading: "Loading the history…",
  historyBy: "{who}",
  currentVersion: "In use now",
  reviewRevision: "Review",
  restore: "Restore",
  restoreTitle: "Restore revision {id}, from {when}?",
  restoreAbout: "The file goes back to this version. Below is what changes.",
  restoreAboutAccount:
    "The account's settings go back to these. Its sign-in, keys and other secrets stay as they are now. Below is what changes.",
  restoreAboutAppearance: "The appearance goes back to this. Below is what changes.",
  restoreGone:
    "This account was removed after this version was kept, or is set in the config file now, so this version cannot be put back on it.",
  restoredWith: "Restored. {notes}",
  whatConfig: "Config file",
  whatAccount: "Account {account}",
  whatAppearance: "Appearance",
  restoreSame: "This version is what pluxy runs already, so nothing would change.",
  restoreNeedsSaved: "Save or discard your edits first.",
  restoreUnverified:
    "Could not verify the current version of the file. Review the changes again before restoring.",
  restoreStale: "The file changed since you opened this revision. Review the changes again before restoring.",
  restored: "Restored.",
  restoreFailed: "Could not restore: {error}",
  byCli: "pluxy command",
  byPanel: "panel",
  byApp: "app",
  byApi: "another program",
  byFile: "file edited by hand",
  byStart: "file read at start",
  byCore: "pluxy",
  revision: "Revision {id}",
  revisionShort: "#{id}",
  accountNotFound: "No entry matches this account. Look for it by its AI service's name.",
  noNewline: "No line break at the end of the file",
});

const UNPARSED = /^the config file does not parse, so it cannot be shown with its secrets hidden: /;

export const fileError = (error: string) =>
  error.replace(UNPARSED, "").replace(LEAD, "").trim().replace(/\.$/, "");

const LEAD = /^invalid config document: /;
