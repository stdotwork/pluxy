$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$clock = [System.Diagnostics.Stopwatch]::StartNew()
$env:PLUXY_HOME = Join-Path $env:USERPROFILE 'trialhome'
$trial = Join-Path $env:USERPROFILE 'trial'
New-Item -ItemType Directory -Path $trial | Out-Null
tar -xf release/pluxy-0.0.1-windows-amd64.tar.gz -C $trial
$exe = Join-Path $trial 'pluxy-0.0.1-windows-amd64/pluxy.exe'
$fake = Start-Process python -ArgumentList @('release/fake-upstream.py', $trial, '49191') -PassThru
function Check-Reply {
  for ($i=0; $i -lt 45; $i++) {
    try { if ((Invoke-RestMethod "http://$address/healthz") -match 'ok') {break} } catch {}
    Start-Sleep -Seconds 1
  }
  & $exe status
  $key = (Get-Content "$env:PLUXY_HOME/config.json" -Raw | ConvertFrom-Json).client_keys[0]
  $answer = Invoke-RestMethod -Uri "http://$address/v1/chat/completions" -Method Post -Headers @{Authorization="Bearer $key"} -ContentType 'application/json' -Body '{"model":"fake-gpt","messages":[{"role":"user","content":"hi"}]}'
  if ($answer.choices[0].message.content -notmatch '^ok from') { throw 'no reply' }
  Write-Output "Answered at $($clock.Elapsed.TotalSeconds)s"
  & $exe usage events
}
try {
  & $exe init -port 0 | Out-Null
  $address = (Get-Content "$env:PLUXY_HOME/config.json" -Raw | ConvertFrom-Json).listen
  $managed = $false
  try {
    & $exe service install
    $managed = $true
  } catch {
    Write-Output "Task registration failed on this runner. Checking the foreground program too. $_"
    $process = Start-Process $exe -ArgumentList 'serve' -PassThru
  }
  Start-Sleep -Seconds 4
  & $exe setup apply --pick pluxy/openai-compatible
  [guid]::NewGuid().ToString() | & $exe account add pluxy/openai-compatible --input base_url=http://127.0.0.1:49191/v1
  Check-Reply
  if ($managed) {
    & $exe service status
    & $exe service stop
    & $exe service start
  } else {
    & $exe stop
    $process.WaitForExit(10000)
    $process = Start-Process $exe -ArgumentList 'serve' -PassThru
  }
  Check-Reply
  & $exe uninstall --yes
  if (!$managed) { throw 'No sign-in task, only foreground restart succeeded' }
  if (Test-Path "$env:PLUXY_HOME/config.json") { throw 'config remained' }
} finally {
  Stop-Process -Id $fake.Id -ErrorAction SilentlyContinue
}
