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
Add-Type @"
using System; using System.Runtime.InteropServices;
public static class W {
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern IntPtr SendMessage(IntPtr h, int msg, IntPtr w, string l);
  [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, int msg, IntPtr w, IntPtr l);
}
"@
function ByClass($cls, $name) {
  $c = New-Object Windows.Automation.PropertyCondition([Windows.Automation.AutomationElement]::ClassNameProperty, $cls)
  if ($name) { $c = New-Object Windows.Automation.AndCondition($c, (New-Object Windows.Automation.PropertyCondition([Windows.Automation.AutomationElement]::NameProperty, $name))) }
  $dlg.FindFirst([Windows.Automation.TreeScope]::Descendants, $c)
}
$edit = ByClass 'Edit' $null
$okBtn = ByClass 'Button' 'OK'
Check ($edit -ne $null -and $okBtn -ne $null) "folder chooser has a box to type a path, and an OK button"
# type the path into the box, then press OK
[W]::SendMessage([IntPtr]$edit.Current.NativeWindowHandle, 0x000C, [IntPtr]::Zero, $Library) | Out-Null   # WM_SETTEXT
[W]::PostMessage([IntPtr]$okBtn.Current.NativeWindowHandle, 0x00F5, [IntPtr]::Zero, [IntPtr]::Zero) | Out-Null # BM_CLICK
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
Check ($st.settings.folder -eq $drop) "last chosen folder remembered after reopening ($($st.settings.folder))"
Stop-Process $app.Id
"All app checks passed."
exit 0
