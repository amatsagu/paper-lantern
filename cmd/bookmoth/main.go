// Command bookmoth runs the private light-novel shelf: a MyAnimeList-style
// catalog for your own library, with a built-in reader.
//
// This is the project skeleton - one placeholder route for now.
package main

import (
	"flag"
	"log"
	"net/http"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	flag.Parse()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(homePage))
	})

	log.Printf("bookmoth: listening on %s", *addr)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}

const homePage = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Bookmoth</title>
  <style>
    :root { color-scheme: dark; }
    body { margin: 0; min-height: 100vh; display: grid; place-items: center;
           background: #14151a; color: #e5e7eb;
           font: 16px/1.6 system-ui, -apple-system, "Segoe UI", sans-serif; }
    main { max-width: 40rem; padding: 2rem; }
    h1 { font-size: 2.2rem; margin: 0 0 .5rem; letter-spacing: .02em; }
    h1 span { color: #8ab4f8; }
    p { color: #9ca3af; }
    code { background: #1f2128; padding: .1rem .35rem; border-radius: .3rem; }
  </style>
</head>
<body>
  <main>
    <h1>Book<span>moth</span></h1>
    <p>Your private light-novel shelf. Catalog, track and read - all in one place.</p>
    <p>Nothing here yet. Start it with <code>go run ./cmd/bookmoth</code> and watch this space grow.</p>
  </main>
</body>
</html>
`
