package webui

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
)

//go:embed assets/*.html assets/*.js assets/*.css
var assets embed.FS

func LocalListener(address string) (net.Listener, error) {
	host, _, e := net.SplitHostPort(address)
	ip, pe := netip.ParseAddr(host)
	if e != nil || pe != nil || !ip.IsLoopback() {
		return nil, errors.New("管理地址仅允许使用回环 IP")
	}
	return net.Listen("tcp", address)
}

func NewHandler(service Settings, key string) http.Handler {
	mux := http.NewServeMux()
	for route, file := range map[string]string{"/{$}": "index.html", "/ui.css": "ui.css", "/tokens.css": "tokens.css", "/ui.js": "ui.js", "/overview.js": "overview.js", "/outputs.js": "outputs.js", "/catalog.js": "catalog.js", "/products.js": "products.js", "/tasks.js": "tasks.js", "/coverage.js": "coverage.js", "/workspace.css": "workspace.css"} {
		mux.HandleFunc("GET "+route, func(w http.ResponseWriter, r *http.Request) {
			b, e := assets.ReadFile("assets/" + file)
			if e != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", mime.TypeByExtension(file[strings.LastIndex(file, "."):]))
			w.Write(b)
		})
	}
	mux.HandleFunc("GET /api/overview", func(w http.ResponseWriter, r *http.Request) {
		status, err := service.WebOverview(r.Context())
		if err != nil {
			http.Error(w, "暂时无法读取处理状态", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(status)
	})
	mux.HandleFunc("GET /api/coverage", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		id := query.Get("account")
		if id == "" {
			http.Error(w, "请选择云账号", http.StatusBadRequest)
			return
		}
		groups, err := service.WebCoverage(r.Context(), query.Get("provider"), id)
		if errors.Is(err, ErrUnknownAccount) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, "暂时无法读取产品覆盖记录", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(groups)
	})
	mux.HandleFunc("GET /api/deliveries", func(w http.ResponseWriter, r *http.Request) {
		events, err := service.WebDeliveries(r.Context())
		if err != nil {
			http.Error(w, "暂时无法读取收发记录", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(events)
	})
	mux.HandleFunc("GET /api/products", func(w http.ResponseWriter, r *http.Request) {
		state := service.WebState()
		query := r.URL.Query()
		var result any = state.Catalogs
		if query.Has("provider") {
			catalog, ok := state.Catalogs[query.Get("provider")]
			if !ok {
				http.Error(w, "云厂商未接入", http.StatusNotFound)
				return
			}
			result = catalog
		} else if query.Has("account") {
			result = []string{}
			for _, ac := range state.Config.Accounts {
				if ac.ID == query.Get("account") {
					result = slices.Sorted(maps.Keys(state.Catalogs[ac.Provider].Products))
					break
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	})
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(service.WebState())
	})
	runProduct := func(w http.ResponseWriter, r *http.Request) {
		typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if typ != "application/json" {
			http.Error(w, "需要 JSON 请求", http.StatusUnsupportedMediaType)
			return
		}
		var selection struct {
			Account, Product string
			From, To         *time.Time
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		dec.DisallowUnknownFields()
		if dec.Decode(&selection) != nil || dec.Decode(&struct{}{}) != io.EOF || selection.Account == "" || selection.Product == "" {
			http.Error(w, "请选择已配置的账号与产品", http.StatusBadRequest)
			return
		}
		// A product with many instances can take longer than the UI's normal write deadline.
		// Closing the connection cancels the cloud requests through r.Context().
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		if r.URL.Path == "/api/backfill" {
			if selection.From == nil || selection.To == nil {
				http.Error(w, "补采需要 RFC3339 格式的开始与结束时间", http.StatusBadRequest)
				return
			}
			result, err := service.BackfillProduct(r.Context(), selection.Account, selection.Product, *selection.From, *selection.To)
			if err != nil && result.Failures == 0 {
				status := http.StatusUnprocessableEntity
				if errors.Is(err, ErrBackfillBusy) {
					status = http.StatusConflict
				}
				http.Error(w, err.Error(), status)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(result)
			return
		}
		if selection.From != nil || selection.To != nil {
			http.Error(w, "指定历史区间时请使用 /api/backfill", http.StatusBadRequest)
			return
		}
		result, err := service.OnceProduct(r.Context(), selection.Account, selection.Product)
		if err != nil && result.RunErrors == 0 {
			status := http.StatusUnprocessableEntity
			if errors.Is(err, ErrCollectionBusy) {
				status = http.StatusConflict
			}
			http.Error(w, err.Error(), status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	}
	mux.HandleFunc("POST /api/collect-product", runProduct)
	mux.HandleFunc("POST /api/backfill", runProduct)
	mux.HandleFunc("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if typ != "application/json" {
			http.Error(w, "需要 JSON 请求", 415)
			return
		}
		var change Change
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
		dec.DisallowUnknownFields()
		if e := dec.Decode(&change); e != nil || dec.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "配置请求无效或过大", 400)
			return
		}
		if e := service.SaveWebSettings(change); e != nil {
			code := 422
			if errors.Is(e, ErrConflict) {
				code = 409
			}
			http.Error(w, e.Error(), code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(service.WebState())
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h := r.Host
		if host, _, e := net.SplitHostPort(h); e == nil {
			h = host
		}
		peer, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !net.ParseIP(peer).IsLoopback() || !(net.ParseIP(strings.Trim(h, "[]")).IsLoopback() || h == "localhost") {
			http.Error(w, "仅允许本机访问", 403)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, e := url.Parse(origin)
			if e != nil || u.Scheme != "http" || !strings.EqualFold(u.Host, r.Host) {
				http.Error(w, "请从本机控制台访问", 403)
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || key == "" || subtle.ConstantTimeCompare([]byte(token), []byte(key)) != 1 {
				http.Error(w, "请输入正确的管理口令", 401)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}
