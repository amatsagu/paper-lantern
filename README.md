# paper-lantern

A private light-novel shelf: catalog, track and read your own library.
This is the shared home of the project and the small tools around it.

## Layout

```
cmd/bookmoth/     placeholder web server (the future reader/tracker app)
cmd/megademo/     standalone megatools demo (download, validate, drive)
mega/             Mega.nz slice: high-level API over megatools
ranobe/           RanobeDB slice: polite API client (retries, backoff, rate limit)
rustdemo/         the same megatools demo in Rust (crates: reqwest, tar, flate2, regex)
```

The project follows a vertical-slice style: each slice is a top-level package
with flat, role-named files (`mega/watcher.go`, `mega/install.go`,
`mega/entry.go`, `mega/mega_test.go`); slices only talk through their public
API, never through shared internals.

## mega package

```go
vault, err := mega.OpenVault("https://mega.nz/folder/...") // installs latest megatools if needed
defer vault.Close()

for entry, err := range vault.Scan() { // lazy; cached after the first full pass
    _ = entry // entry.Path, entry.Name, entry.IsDir, entry.Link, entry.Parent
}
all, err := vault.All()                    // eager convenience
kids, err := vault.List("7th Time Loop")   // one level
err = vault.Walk("", func(e mega.Entry) bool { ...; return true })
hits, err := vault.Filter("volume 01")     // case-insensitive name filter
local, err := vault.Download(entry, "./downloads") // single file via its link
```

- megatools can be **embedded** in the Go binary: drop
  `megatools-<version>-<platform>.tar.gz` into `mega/embedded/` before building
  and `go:embed` bakes it in - one self-contained binary per platform. The
  binary is validated structurally (gzip/tar integrity + ELF magic) and
  extracted to `~/.cache/paper-lantern/megatools/<version>/`. Without an
  embedded archive (or when xff.cz has a newer build) it is downloaded from
  `xff.cz/megatools/builds/builds/`.
- megatools has built-in transfer rate limiting (`--limit-speed`, KiB/s);
  pass it through with `mega.WithTransferLimit(kib)`. The vault additionally
  paces child processes (`mega.WithMinInterval`, default 1s).
- megatools has no JSON output; the vault parses its plain-text listing.
- The static megatools build needs a CA bundle for Mega's storage servers.
  The vault passes `MEGATOOLS_CA_BUNDLE` **only to its child processes**
  (first hit from the system bundle paths; override by exporting it yourself).
  The app and the system trust store are untouched.

## ranobe package

```go
c := ranobe.New() // 50 req/min, 4 retries with exponential backoff + jitter

hits, err := c.SearchByName("7th Time Loop", 5) // []Series (list-level fields)
full, err := c.SearchByID(11430)                // Series incl. author, tags, volumes
```

`Series` carries: ranobe id, English & Japanese titles, romaji, author,
volume count, tags, volumes (`Volume`: ranobe book id, title, number, release
date, cover URL), publication status, web-novel origin. `Series.CoverURL()`
returns the latest volume's cover (or the search-result cover when volumes are
not loaded); the API returns image metadata and the bytes live at
`images.ranobedb.org`. Tunables:
`WithRateLimit`, `WithRetries`, `WithBackoff`, `WithBaseURL`, `WithHTTPClient`.

## Run

```sh
go run ./cmd/bookmoth      # http://localhost:8080
go run ./cmd/megademo -link "<mega link>"
cd rustdemo && cargo run -- "<mega link>"
```
