package authweb

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Config struct {
	ListenAddr string
	Timeout    time.Duration
	OnNPSSO    func(ctx context.Context, npsso string) error
}

type SessionInfo struct {
	URL       string    `json:"url"`
	Nonce     string    `json:"nonce"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type Server struct {
	mu      sync.Mutex
	httpSrv *http.Server
	ln      net.Listener
	nonce   string
	active   atomic.Bool
	used     atomic.Bool
	failures atomic.Int32
	timer    *time.Timer
	onNPSSO  func(ctx context.Context, npsso string) error
}

const formHTML = `<!doctype html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>PS5 Chat — Steam Deck Login</title>
<style>body{font-family:system-ui,sans-serif;background:#10141c;color:#e6edf3;max-width:520px;margin:24px auto;padding:0 16px}
a{color:#58a6ff}input,button{width:100%;padding:12px;margin:8px 0;border-radius:8px;border:1px solid #30363d;background:#161b22;color:#fff;font-size:16px}
button{background:#0070d1;border:none;font-weight:600;cursor:pointer}.warn{background:#2d2006;border:1px solid #9e6a03;padding:12px;border-radius:8px;margin-bottom:16px}</style></head>
<body>
<h2>PS5 Chat for Steam Deck</h2>
<div class="warn"><strong>Notice:</strong> Uses unofficial PSN endpoints. Testing with a secondary/burner PSN account is strongly recommended.</div>
<ol>
<li>Sign in at <a href="https://my.playstation.com/" target="_blank" rel="noopener">my.playstation.com</a>.</li>
<li>Open <a href="https://ca.account.sony.com/api/v1/ssocookie" target="_blank" rel="noopener">ca.account.sony.com/api/v1/ssocookie</a> and copy the <code>npsso</code> string.</li>
<li>Paste it below to send it directly to your Steam Deck over local Wi-Fi.</li>
</ol>
<form method="POST" action="/submit">
<input type="hidden" name="nonce" value="{{.Nonce}}">
<input type="password" name="npsso" placeholder="64-character npsso token" required autocomplete="off">
<button type="submit">Connect Steam Deck</button>
</form></body></html>`

var pageTmpl = template.Must(template.New("login").Parse(formHTML))

func Start(cfg Config) (*Server, SessionInfo, error) {
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "0.0.0.0:0"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Minute
	}

	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return nil, SessionInfo{}, err
	}
	nonce := hex.EncodeToString(nonceBytes)

	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return nil, SessionInfo{}, err
	}

	s := &Server{
		ln:      ln,
		nonce:   nonce,
		onNPSSO: cfg.OnNPSSO,
	}
	s.active.Store(true)

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/submit", s.handleSubmit)
	s.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	host := detectLANHost(ln.Addr())
	expires := time.Now().UTC().Add(cfg.Timeout)
	info := SessionInfo{
		URL:       fmt.Sprintf("http://%s", host),
		Nonce:     nonce,
		ExpiresAt: expires,
	}

	s.mu.Lock()
	s.timer = time.AfterFunc(cfg.Timeout, func() { s.Stop() })
	s.mu.Unlock()
	go func() {
		_ = s.httpSrv.Serve(ln)
		s.active.Store(false)
	}()

	return s, info, nil
}

func (s *Server) Active() bool { return s.active.Load() }

func (s *Server) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active.Swap(false) {
		return
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	if s.httpSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.httpSrv.Shutdown(ctx)
	}
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if !s.Active() {
		http.Error(w, "login session expired", http.StatusGone)
		return
	}
	gotToken := r.URL.Query().Get("t")
	if subtle.ConstantTimeCompare([]byte(gotToken), []byte(s.nonce)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = pageTmpl.Execute(w, struct{ Nonce string }{Nonce: s.nonce})
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.Active() {
		http.Error(w, "login session expired", http.StatusGone)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	gotNonce := r.FormValue("nonce")
	if subtle.ConstantTimeCompare([]byte(gotNonce), []byte(s.nonce)) != 1 {
		http.Error(w, "invalid session nonce", http.StatusForbidden)
		return
	}
	npsso := strings.TrimSpace(r.FormValue("npsso"))
	if npsso == "" {
		http.Error(w, "missing npsso", http.StatusBadRequest)
		return
	}
	if !s.used.CompareAndSwap(false, true) {
		http.Error(w, "session already completed", http.StatusGone)
		return
	}
	if s.onNPSSO != nil {
		if err := s.onNPSSO(r.Context(), npsso); err != nil {
			if s.failures.Add(1) >= 3 {
				go s.Stop()
			} else {
				s.used.Store(false)
			}
			http.Error(w, "authentication failed", http.StatusUnauthorized)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("<h3>Connected! You can return to your Steam Deck now.</h3>"))
	go s.Stop()
}

func detectLANHost(addr net.Addr) string {
	tcpAddr, ok := addr.(*net.TCPAddr)
	if !ok {
		return addr.String()
	}
	if tcpAddr.IP != nil && !tcpAddr.IP.IsUnspecified() {
		return tcpAddr.String()
	}
	// Best-effort LAN IP discovery
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err == nil {
		defer conn.Close()
		if local, ok := conn.LocalAddr().(*net.UDPAddr); ok && local.IP != nil {
			return fmt.Sprintf("%s:%d", local.IP.String(), tcpAddr.Port)
		}
	}
	return fmt.Sprintf("127.0.0.1:%d", tcpAddr.Port)
}
