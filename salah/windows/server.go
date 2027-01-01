// Salah Times: a small local server plus a browser app window. Everything listens on 127.0.0.1 only.
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed site
var siteFS embed.FS

const appName = "مواقيت الصلاة"

// Recordings the program may download: the page's own list, generated with it.
//
//go:embed voices.json
var voicesJSON []byte

var voices struct {
	Calls map[string][2]string
	Quran map[string]int // bitrate on cdn.islamic.network, or 0 for a folder on everyayah.com
	Ayahs []int
}

func init() {
	if err := json.Unmarshal(voicesJSON, &voices); err != nil {
		panic(err)
	}
}

func ayahURL(id string, rate, n int) string {
	if rate > 0 {
		return fmt.Sprintf("https://cdn.islamic.network/quran/audio/%d/ar.%s/%d.mp3", rate, id, n)
	}
	s := 0
	for n > voices.Ayahs[s] {
		n -= voices.Ayahs[s]
		s++
	}
	return fmt.Sprintf("https://everyayah.com/data/%s/%03d%03d.mp3", id, s+1, n)
}

var (
	client   = &http.Client{Timeout: 3 * time.Minute}
	fetchMu  sync.Map
	open     atomic.Int32
	lastSeen atomic.Int64
)

func dataDir() string {
	d := os.Getenv("LOCALAPPDATA")
	if d == "" {
		d, _ = os.UserCacheDir()
	}
	return filepath.Join(d, "SalahTimes")
}

// A key kept in the user's own folder, so that no web page can talk to this server.
func loadKey(dir string) (string, error) {
	p := filepath.Join(dir, "key")
	if b, err := os.ReadFile(p); err == nil && len(b) == 48 {
		return string(b), nil
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	k := hex.EncodeToString(b)
	return k, os.WriteFile(p, []byte(k), 0o600)
}

// Download once, then serve from disk. The file appears only when it is complete.
func cached(url, path string) error {
	mu, _ := fetchMu.LoadOrStore(path, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "SalahTimes/1.0 (personal desktop app)")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(res.Body, 64<<20))
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil && (n == 0 || (res.ContentLength > 0 && n != res.ContentLength)) {
		err = errors.New("incomplete download")
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func handler(key, host, dir string) http.Handler {
	site, _ := fs.Sub(siteFS, "site")
	files := http.FileServer(http.FS(site))
	m := http.NewServeMux()
	send := func(w http.ResponseWriter, r *http.Request, url, path, typ string) {
		if err := cached(url, path); err != nil {
			http.Error(w, "download failed", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", typ)
		http.ServeFile(w, r, path)
	}
	m.HandleFunc("GET /audio/call/{name}", func(w http.ResponseWriter, r *http.Request) {
		n := r.PathValue("name")
		c, ok := voices.Calls[n]
		if !ok {
			http.NotFound(w, r)
			return
		}
		send(w, r, c[0], filepath.Join(dir, "audio", n), c[1])
	})
	m.HandleFunc("GET /audio/quran/{id}/{n}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		n, err := strconv.Atoi(r.PathValue("n"))
		rate, ok := voices.Quran[id]
		if !ok || err != nil || n < 1 || n > 6236 {
			http.NotFound(w, r)
			return
		}
		send(w, r, ayahURL(id, rate, n), filepath.Join(dir, "audio", id, strconv.Itoa(n)+".mp3"), "audio/mpeg")
	})
	m.HandleFunc("POST /api/notify", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Title, Sub string }
		if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b) != nil || b.Title == "" {
			http.Error(w, "bad request", 400)
			return
		}
		stopped, err := showBanner(b.Title, b.Sub)
		if err != nil {
			http.Error(w, "no banner", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"stopped":%v}`, stopped)
	})
	m.HandleFunc("POST /api/notify/close", func(w http.ResponseWriter, r *http.Request) { closeBanner(); w.WriteHeader(204) })
	// Held open by the window. When no window holds it any more, the program ends.
	m.HandleFunc("GET /api/alive", func(w http.ResponseWriter, r *http.Request) {
		open.Add(1)
		defer func() { open.Add(-1); lastSeen.Store(time.Now().Unix()) }()
		w.Header().Set("Content-Type", "text/event-stream")
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			if _, err := io.WriteString(w, ": ok\n\n"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-t.C:
			}
		}
	})
	m.Handle("GET /", files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "forbidden", 403)
			return
		}
		same := func(s string) bool { return subtle.ConstantTimeCompare([]byte(s), []byte(key)) == 1 }
		if r.URL.Path == "/" && same(r.URL.Query().Get("k")) {
			http.SetCookie(w, &http.Cookie{Name: "salah", Value: key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 400 * 86400})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		c, err := r.Cookie("salah")
		if err != nil || !same(c.Value) {
			http.Error(w, "forbidden", 403)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline' data: blob:; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if !strings.HasPrefix(r.URL.Path, "/audio/") {
			h.Set("Cache-Control", "no-cache")
		}
		m.ServeHTTP(w, r)
	})
}

// The port stays the same between runs, because the window's saved page and city belong to it.
func listen() (net.Listener, string, bool) {
	for p := 47613; p < 47618; p++ {
		host := fmt.Sprintf("127.0.0.1:%d", p)
		if l, err := net.Listen("tcp4", host); err == nil {
			return l, host, false
		}
		c := &http.Client{Timeout: 2 * time.Second}
		if r, err := c.Get("http://" + host + "/"); err == nil {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 64))
			r.Body.Close()
			if r.StatusCode == 403 && strings.HasPrefix(string(b), "forbidden") {
				return nil, host, true // already running
			}
		}
	}
	return nil, "", false
}

func run() error {
	dir := dataDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	key, err := loadKey(dir)
	if err != nil {
		return err
	}
	l, host, running := listen()
	if host == "" {
		return errors.New("no free port")
	}
	url := "http://" + host + "/?k=" + key
	if running {
		return openWindow(url, dir)
	}
	lastSeen.Store(time.Now().Add(75 * time.Second).Unix())
	go http.Serve(l, handler(key, host, dir))
	if err := openWindow(url, dir); err != nil {
		return err
	}
	for {
		time.Sleep(2 * time.Second)
		if open.Load() == 0 && time.Now().Unix()-lastSeen.Load() > 12 {
			return nil
		}
	}
}
