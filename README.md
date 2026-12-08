# FilmCheck

Finds films on your NAS (or any folder) that are **in the wrong language**, are **missing content** (cut off, broken endings, much shorter than the real film, missing parts) or are **poor quality** (low resolution, blocky, cinema recordings, poor sound).

## Download

**[⬇ Download filmcheck.exe](https://github.com/Jonlines94/Flimcheck/raw/main/download/filmcheck.exe)**

Then double-click it. If Windows says *"Windows protected your PC"*, click **More info**, then **Run anyway** (it appears because the program is new and unsigned).

FilmCheck opens in your web browser. The first time, it downloads the free FFmpeg video tools it needs (about 180 MB, one time only). Then:

1. Click **Browse…** and pick your films folder, or paste a path like `\\NAS\Movies`.
2. Click **Start scan**.
3. Click the coloured boxes to see films in the wrong language, with missing content, or in poor quality. Each film has **Play**, **Show in folder** and **Mark as OK** buttons.

Reports are also saved to `Documents\FilmCheck Reports` (open the CSV in Excel). FilmCheck only reads your films; it never changes, moves or deletes anything.

See [download/README.txt](download/README.txt) for details of every check.

## Building it yourself

Needs [Go](https://go.dev) 1.24 or newer:

```
go build -ldflags "-s -w" -o filmcheck.exe .
```

(From Linux or Mac, prefix with `GOOS=windows GOARCH=amd64`.) Every push is built and tested on Windows by GitHub Actions; the built exe is attached to each run.
