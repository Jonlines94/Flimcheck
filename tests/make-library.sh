#!/usr/bin/env bash
# Builds a test film library: real problems, plus look-alikes that must NOT
# be flagged. Usage: make-library.sh <ffmpeg> <folder>
set -euo pipefail
FF="$1"; T="$2"; mkdir -p "$T"; cd "$T"
V="-f lavfi -i testsrc2=size=1280x720:rate=25 -f lavfi -i sine=frequency=440"
E="-c:v mpeg4 -b:v 4000k -c:a aac -ac 2 -b:a 160k -t 300"
mk() { mkdir -p "$(dirname "$1")"; "$FF" -v error -y $V $E -metadata:s:a:0 language="${2:-eng}" "$1"; }

# --- must NOT be flagged ---
mk "Good Film (2010)/Good Film (2010).mkv"
mkdir -p "Good Film (2010)/Subs"; echo 1 > "Good Film (2010)/Subs/English.srt"
mk "Harry Potter Part 1 (2010)/Harry Potter and the Deathly Hallows Part 1 (2010).mkv"
mk "French Kiss (1995)/French Kiss (1995).mkv"
mk "Trailer Park Boys The Movie (2006)/Trailer Park Boys The Movie (2006).mkv"
mk "US Tag (2013)/US Tag (2013).mkv" en-US
mk "Shorts/Short Film (2015).mkv"
mkdir -p "Artwork"; echo x > Artwork/poster.jpg
mkdir -p "Casablanca (1942)"
"$FF" -v error -y $V -c:v mpeg4 -b:v 4000k -c:a aac -ac 1 -t 300 -metadata:s:a:0 language=eng "Casablanca (1942)/Casablanca (1942).mkv"

# --- must be flagged ---
mk "French Film (2012)/French Film (2012).mkv" fre
mkdir -p "Mystery.2015.FRENCH.720p"; "$FF" -v error -y $V $E "Mystery.2015.FRENCH.720p/Mystery.2015.FRENCH.720p.mkv"
mk full.mkv; mkdir -p "Cut Off (2018)"; head -c $(( $(stat -c%s full.mkv) / 2 )) full.mkv > "Cut Off (2018)/Cut Off (2018).mkv"; rm full.mkv
mkdir -p "Frozen End (2016)"
"$FF" -v error -y -f lavfi -i testsrc2=size=1280x720:rate=25:duration=200 -f lavfi -i sine=frequency=440:duration=200 \
  -vf tpad=stop_mode=clone:stop_duration=100 -af apad=whole_dur=300 -c:v mpeg4 -b:v 4000k -c:a aac -ac 2 -t 300 \
  -metadata:s:a:0 language=eng "Frozen End (2016)/Frozen End (2016).mkv"
mkdir -p "Black End (2014)"
"$FF" -v error -y -f lavfi -i testsrc2=size=1280x720:rate=25:duration=200 -f lavfi -i color=black:size=1280x720:rate=25:duration=100 \
  -f lavfi -i sine=frequency=440:duration=200 -filter_complex "[0:v][1:v]concat=n=2:v=1[v];[2:a]apad=whole_dur=300[a]" \
  -map "[v]" -map "[a]" -c:v mpeg4 -b:v 4000k -c:a aac -ac 2 -metadata:s:a:0 language=eng "Black End (2014)/Black End (2014).mkv"
mk "Two Parter (1999)/Two Parter (1999) CD1.mkv"
mkdir -p "Missing (2020)"; echo nfo > "Missing (2020)/movie.nfo"
mk "Newfilm.2024.HDCAM.x264/Newfilm.2024.HDCAM.x264.mkv"
mkdir -p "Old DVD Rip (1995)"
"$FF" -v error -y -f lavfi -i testsrc2=size=640x352:rate=25 -f lavfi -i sine=frequency=440 -c:v mpeg4 -b:v 150k -c:a aac -ac 2 -b:a 64k -t 300 \
  -metadata:s:a:0 language=eng "Old DVD Rip (1995)/Old DVD Rip (1995).mkv"
mkdir -p "Silent (2001)"; "$FF" -v error -y -f lavfi -i testsrc2=size=1280x720:rate=25 -c:v mpeg4 -b:v 4000k -t 300 "Silent (2001)/Silent (2001).mkv"
mkdir -p "Broken (2005)"; head -c 2000000 /dev/urandom > "Broken (2005)/Broken (2005).mkv"
mkdir -p "Downloading (2021)"; echo x > "Downloading (2021)/Downloading (2021).mkv.part"
echo "Test library ready."
