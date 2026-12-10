FilmCheck - find films in the wrong language, with missing content,
or in poor quality
=======================================================================

HOW TO USE
1. Double-click filmcheck.exe.
   (If Windows shows "Windows protected your PC", click "More info" and
   then "Run anyway". It appears because the program is new and unsigned.)
2. FilmCheck opens in its own window. Close the window to quit.
3. The first time only, it downloads the free FFmpeg video tools
   (about 180 MB). Wait for the blue bar to finish.
4. Click "Choose folder..." and pick your films folder. You can also
   type or paste a path like \\NAS\Movies or Z:\Films, or drag a folder
   onto filmcheck.exe.
5. Click Start scan. Results appear as it goes. On a large NAS library
   the first scan can take a while (roughly 5-20 seconds per film).
   You can stop and use your PC as normal.

RESULTS
Click the coloured boxes to see each kind of problem:
  Wrong language   - no audio in your language, file name says FRENCH etc.,
                     or your language is there but isn't the default
  Missing content  - cut off before the end, frozen or blank endings,
                     much shorter than the film's official running time,
                     no sound, damaged files, CD2 missing, unfinished downloads
  Poor quality     - low resolution, blocky low-bitrate copies, cinema
                     recordings (CAM/TS), mono or low-quality sound
Each film has buttons to Play it, Show it in its folder, or "Mark as OK"
(for example, a foreign film you meant to keep) so it stops being counted.
"Delete..." removes the film file, or its whole folder - it asks first.
On a NAS this is permanent: Windows has no Recycle Bin for network drives.
"Open report" and "Open in Excel" open the saved list. Reports are kept in
Documents\FilmCheck Reports.

RED vs YELLOW
Red = almost certainly a problem. Yellow = worth a quick look.

GOOD TO KNOW
- FilmCheck updates itself: when there's a new version you'll see an
  "Install update" button at the top. You can also click "Check for
  updates" at the bottom of the page.
- FilmCheck only reads your files. It never changes, moves or deletes
  anything on your NAS.
- The official running-time check uses Wikidata (free, no account).
  It works best when films are named like "Inception (2010)".
- "Listen to the audio" (beta) downloads a speech model (about 150 MB)
  and listens to two short clips of each film to work out the language,
  even when the labels are missing or wrong. It's slower.
- Settings, downloaded tools and the last scan are kept in
  %LOCALAPPDATA%\FilmCheck. Delete that folder to start fresh.
