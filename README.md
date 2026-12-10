# FilmCheck

Finds films on your NAS (or any folder) that are **in the wrong language**, are **missing content** (cut off, broken endings, much shorter than the real film, missing parts) or are **poor quality** (low resolution, blocky, cinema recordings, poor sound).

## Download

**[⬇ Download filmcheck.exe](https://github.com/Jonlines94/Flimcheck/releases/latest/download/filmcheck.exe)**

Then double-click it. If Windows says *"Windows protected your PC"*, click **More info**, then **Run anyway** (it appears because the program is new and unsigned).

FilmCheck opens in its own window. The first time, it downloads the free FFmpeg video tools it needs (about 180 MB, one time only). Then:

1. Click **Choose folder…** and pick your films folder, type or paste a path like `\\NAS\Movies`, or drag a folder onto `filmcheck.exe`.
2. Click **Start scan**.
3. Click the coloured boxes to see films in the wrong language, with missing content, or in poor quality. Each film has **Play**, **Show in folder**, **Mark as OK** and **Delete…** buttons. Delete asks first, and lets you remove just the film file or its whole folder. On a NAS, deleting is permanent (Windows has no Recycle Bin there).

FilmCheck updates itself: when a new version is out, it shows an **Install update** button.

Reports are also saved to `Documents\FilmCheck Reports` (open the CSV in Excel). FilmCheck only reads your films; it never changes, moves or deletes anything.

See [download/README.txt](download/README.txt) for details of every check.

## Building it yourself

Needs [Go](https://go.dev) 1.24 or newer:

```
go build -ldflags "-s -w -H windowsgui" -o filmcheck.exe .
```

(From Linux or Mac, prefix with `GOOS=windows GOARCH=amd64`.) Every push is built and tested on Windows by GitHub Actions.

## Publishing an update

1. Describe the changes in `release-notes.md` (this is what users see in the app).
2. Bump `version` in `main.go`.
3. Push to `main`.

The Release workflow builds `filmcheck.exe`, publishes it with its SHA-256 fingerprint, and then checks on Windows that an older copy updates itself to it through the app.
