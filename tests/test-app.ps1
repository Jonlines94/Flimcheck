# Drives the real FilmCheck window on Windows: opens it, uses the folder
# chooser like a person would, runs a scan, checks the results, the saved
# reports, "Mark as OK", and dragging a folder onto filmcheck.exe.
param([string]$Exe, [string]$Library)
$ErrorActionPreference = 'Stop'
$Exe = (Resolve-Path $Exe).Path
$Library = (Resolve-Path $Library).Path
$base = 'http://127.0.0.1:47615'
function Check($ok, $what) { if ($ok) { "  ok: $what" } else { throw "FAILED: $what" } }

Get-Process filmcheck -ErrorAction SilentlyContinue | Stop-Process -Force
$app = Start-Process $Exe -PassThru
Start-Sleep 8
$tok = (Get-Content "$env:LOCALAPPDATA\FilmCheck\session.json" | ConvertFrom-Json).Token
$h = @{ 'X-Token' = $tok }
function Api($path, $body) { Invoke-RestMethod "$base$path" -Method Post -Headers $h -ContentType 'application/json' -Body ($body | ConvertTo-Json -Compress) }
function State { Invoke-RestMethod "$base/api/state" -Headers $h }

Check ((Get-Content "$env:LOCALAPPDATA\FilmCheck\filmcheck.log") -match 'window open') "FilmCheck window opened"
Check ((Invoke-WebRequest "$base/api/state" -UseBasicParsing -SkipHttpErrorCheck).StatusCode -eq 403) "app refuses requests without its key"

# --- "Choose folder..." : the Windows folder chooser, typing a path into it ---
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
$pick = Start-ThreadJob -ScriptBlock { param($b, $t) Invoke-RestMethod "$b/api/pick" -Method Post -Headers @{ 'X-Token' = $t } -ContentType 'application/json' -Body '{"Start":""}' } -ArgumentList $base, $tok
$root = [Windows.Automation.AutomationElement]::RootElement
$dlg = $null
for ($i = 0; $i -lt 30 -and -not $dlg; $i++) {
  Start-Sleep 1
  $dlg = $root.FindFirst([Windows.Automation.TreeScope]::Descendants,
    (New-Object Windows.Automation.PropertyCondition([Windows.Automation.AutomationElement]::NameProperty, 'Browse For Folder')))
}
Check ($dlg -ne $null) "folder chooser appeared"
$edit = $null
for ($i = 0; $i -lt 10 -and -not $edit; $i++) {
  $edit = $dlg.FindFirst([Windows.Automation.TreeScope]::Descendants,
    (New-Object Windows.Automation.PropertyCondition([Windows.Automation.AutomationElement]::ControlTypeProperty, [Windows.Automation.ControlType]::Edit)))
  if (-not $edit) { Start-Sleep 1 }
}
if (-not $edit) {
  "The chooser contains:"
  $all = $dlg.FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.Condition]::TrueCondition)
  foreach ($e in $all) { "    $($e.Current.ControlType.ProgrammaticName) '$($e.Current.Name)' class=$($e.Current.ClassName)" }
}
Check ($edit -ne $null) "folder chooser has a box to type a path"
$edit.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).SetValue($Library)
$okBtn = $dlg.FindFirst([Windows.Automation.TreeScope]::Descendants, (New-Object Windows.Automation.AndCondition(
  (New-Object Windows.Automation.PropertyCondition([Windows.Automation.AutomationElement]::ControlTypeProperty, [Windows.Automation.ControlType]::Button)),
  (New-Object Windows.Automation.PropertyCondition([Windows.Automation.AutomationElement]::NameProperty, 'OK')))))
$okBtn.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
$picked = Receive-Job $pick -Wait -AutoRemoveJob
Check ($picked.folder -eq $Library) "folder chooser returned the typed folder ($($picked.folder))"

# --- a full scan from the window ---
Api '/api/scan' @{ folder = $picked.folder; lang = 'eng'; checkEndings = $true; checkRuntime = $false; checkQuality = $true; minRes = '720'; minMinutes = 1; workers = 4 } | Out-Null
$st = $null
for ($i = 0; $i -lt 300; $i++) { Start-Sleep 2; $st = State; if (-not $st.running) { break } }
Check (-not $st.running) "scan finished"
"  scanned $($st.count) results; phase $($st.progress.phase)"
$r = $st.results
function Has($name, $text) { ($r | Where-Object { $_.name -like "*$name*" -and (($_.issues | ForEach-Object msg) -join ' ') -like "*$text*" }) -ne $null }
function Clean($name) { ($r | Where-Object { $_.name -like "*$name*" -and $_.isFile -and $_.status -eq 0 }) -ne $null }
Check (Has 'French Film' 'Wrong language') "wrong-language film found"
Check (Has 'Cut Off' 'Cut off') "cut-off film found"
Check (Has 'Frozen End' 'Broken ending') "broken ending found"
Check (Has 'HDCAM' 'Poor source') "cinema recording found"
Check (Clean 'Harry Potter') "'Part 1' film left alone"
Check (Clean 'French Kiss') "'French Kiss' left alone"
Check (Clean 'Trailer Park') "'Trailer Park Boys' scanned and OK"
Check (Test-Path $st.report) "HTML report saved ($($st.report))"
Check ((Get-ChildItem (Split-Path $st.report) -Filter *.csv).Count -ge 1) "Excel (CSV) report saved"

# --- Mark as OK ---
$french = ($r | Where-Object { $_.name -like '*French Film*' }).path
Api '/api/ignore' @{ Path = $french; Ignored = $true } | Out-Null
Check ((State).ignored.$french -eq $true) "'Mark as OK' remembered"
Api '/api/ignore' @{ Path = $french; Ignored = $false } | Out-Null

# --- drag a folder onto filmcheck.exe while it's open: the window fills it in ---
$drop = Join-Path $Library 'Good Film (2010)'
$second = Start-Process $Exe -ArgumentList "`"$drop`"" -PassThru
Start-Sleep 5
Check $second.HasExited "second copy handed over to the open window"
$st = State
Check ($st.prefill -eq $drop) "dropped folder filled in ($($st.prefill))"

# --- settings and last results survive closing and reopening ---
Stop-Process $app.Id
Start-Sleep 2
$app = Start-Process $Exe -PassThru
Start-Sleep 8
$st = State
Check ($st.count -gt 10) "last scan's results shown again after reopening ($($st.count))"
Check ($st.settings.folder -eq $Library) "folder remembered after reopening"
Stop-Process $app.Id
"All app checks passed."
