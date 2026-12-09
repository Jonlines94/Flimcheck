# Tests "Listen to the audio" for real: makes films whose soundtrack is
# English speech (Windows' own speech voice), labels one as French, and
# checks FilmCheck hears that it's really English.
param([string]$Exe, [string]$Work)
$ErrorActionPreference = 'Stop'
$Exe = (Resolve-Path $Exe).Path
New-Item -ItemType Directory -Force $Work | Out-Null
$Work = (Resolve-Path $Work).Path
$ff = "$env:LOCALAPPDATA\FilmCheck\tools\ffmpeg.exe"
function Check($ok, $what) { if ($ok) { "  ok: $what" } else { throw "FAILED: $what" } }

$para = "The old lighthouse keeper climbed the stairs every evening to light the great lamp. " +
  "Ships passing through the narrow channel depended on its steady beam to avoid the rocks below. " +
  "One stormy night, the wind howled so fiercely that the windows rattled in their frames, " +
  "and the keeper wondered whether the light would hold until morning. " +
  "He thought about his daughter, who lived in the city and wrote to him every week, " +
  "telling him about her work at the hospital and the friends she had made. "
$text = ($para * 9)
$wav = Join-Path $Work 'speech.wav'
$tts = "Add-Type -AssemblyName System.Speech; `$s = New-Object System.Speech.Synthesis.SpeechSynthesizer; `$s.SetOutputToWaveFile('$wav'); `$s.Speak([IO.File]::ReadAllText('$Work\text.txt')); `$s.Dispose()"
Set-Content "$Work\text.txt" $text
powershell.exe -NoProfile -Command $tts
Check (Test-Path $wav) "speech recorded"

$lib = Join-Path $Work 'lib'
New-Item -ItemType Directory -Force "$lib\Tagged French (2015)", "$lib\No Label (2016)" | Out-Null
& $ff -v error -y -f lavfi -i testsrc2=size=1280x720:rate=25 -i $wav -shortest -c:v mpeg4 -b:v 4000k -c:a aac -ac 2 -metadata:s:a:0 language=fre "$lib\Tagged French (2015)\Tagged French (2015).mkv"
& $ff -v error -y -f lavfi -i testsrc2=size=1280x720:rate=25 -i $wav -shortest -c:v mpeg4 -b:v 4000k -c:a aac -ac 2 "$lib\No Label (2016)\No Label (2016).mkv"

"Downloading the listener (as the app does on first use)..."
& $Exe -listen -setup | Out-String | Write-Host
Check (Test-Path "$env:LOCALAPPDATA\FilmCheck\tools\whisper-cli.exe") "listener downloaded"
Check (Test-Path "$env:LOCALAPPDATA\FilmCheck\tools\ggml-base.bin") "language model downloaded"

$out = & $Exe -listen -runtime=false -endings=false -quality=false -min-minutes 1 -out "$Work\r1" $lib | Out-String
$out
Check ($out -match 'tagged French but sounds English') "heard English under a French label"
Check (-not ($out -match "No Label[\s\S]*isn't labelled")) "unlabelled English film confirmed as English by listening"

$out = & $Exe -lang fre -listen -runtime=false -endings=false -quality=false -min-minutes 1 -out "$Work\r2" $lib | Out-String
$out
Check ($out -match 'tagged French but the audio is actually English') "wrong language caught despite a correct-looking label"
"All listening checks passed."
exit 0
