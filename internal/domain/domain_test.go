package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/db"
	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
	"github.com/jaymart1983/homelab-ops/platform/pkg/server"
)

func makeTestJPEG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMediaStorageAndPhotoProcessor(t *testing.T) {
	st, err := NewMediaStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResolveRel("../../etc/passwd"); err == nil {
		t.Fatal("expected path escape error")
	}

	raw := makeTestJPEG(t, 1600, 1000, color.RGBA{R: 15, G: 118, B: 110, A: 255})
	proc, err := ProcessPhotoBytes(st, raw, "jpg")
	if err != nil {
		t.Fatal(err)
	}
	if proc.Width != 1600 || proc.Height != 1000 || proc.MIMEType != "image/jpeg" {
		t.Fatalf("unexpected photo result: %+v", proc)
	}
	medFull, err := st.ResolveRel(proc.MediumPath)
	if err != nil {
		t.Fatal(err)
	}
	thumbFull, err := st.ResolveRel(proc.ThumbPath)
	if err != nil {
		t.Fatal(err)
	}

	sheet, err := BuildContactSheet([]ContactSheetTile{
		{Label: "Box #1 Kitchen", Path: medFull},
		{Label: "Box #2 Garage", Path: thumbFull},
	})
	if err != nil || len(sheet) < 500 {
		t.Fatalf("contact sheet failed: err=%v len=%d", err, len(sheet))
	}
}

func TestParseGeminiJSONAndHaversine(t *testing.T) {
	raw := "```json\n{\"detected_scope\":\"box\",\"box_number\":7,\"items\":[{\"name\":\"Green tablecloth\",\"quantity\":1}]}\n```"
	parsed, err := parseGeminiJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	if bn := intField(parsed, "box_number"); bn == nil || *bn != 7 {
		t.Fatalf("expected box_number 7, got %v", bn)
	}
	if d := HaversineMiles(37.7749, -122.4194, 37.7749, -122.4194); d != 0 {
		t.Fatalf("expected 0 miles, got %f", d)
	}
}

func TestPostgresEndToEndAPIAndMCP(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping Postgres integration test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":          "boxes",
			"APP_NAME":          "Boxes",
			"APP_PUBLIC_ORIGIN": "http://127.0.0.1:8080",
			"APP_SESSION_KEY":   strings.Repeat("x", 32),
			"AUTH_DEV_LOGIN":    "1",
			"DATABASE_URL":      dsn,
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}
	storage, err := NewMediaStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	domSvc := NewService(pool, cfg, Options{MaxUploadBytes: 64 << 20}, storage)
	defer domSvc.Close()

	authStore := auth.NewPostgresStore(pool)
	authSvc := auth.NewService(cfg, authStore, nil)
	mcpStore := mcp.NewPostgresStore(pool)
	mcpSrv := mcp.NewServer(cfg, mcpStore, authSvc, authStore)
	domSvc.RegisterMCP(mcpSrv)

	mux := http.NewServeMux()
	authSvc.RegisterRoutes(mux)
	mcpSrv.RegisterRoutes(mux)
	domSvc.RegisterRoutes(mux, authSvc)

	handler := server.NewHandler(server.Options{
		Config:          cfg,
		Mux:             mux,
		ExtraCSRFExempt: []string{"/api/uploads/t/"},
	})

	// 1. Healthz works unauthenticated
	recHealth := httptest.NewRecorder()
	handler.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recHealth.Code != http.StatusOK {
		t.Fatalf("healthz failed: %d", recHealth.Code)
	}

	// 2. Dev login + create box + add item + search
	recLogin := httptest.NewRecorder()
	handler.ServeHTTP(recLogin, httptest.NewRequest(http.MethodPost, "/auth/dev/login", strings.NewReader(`{"email":"tester@localhost"}`)))
	if recLogin.Code != http.StatusOK {
		t.Fatalf("dev login failed: %d %s", recLogin.Code, recLogin.Body.String())
	}
	cookies := recLogin.Result().Cookies()

	doAuthReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	recBox := doAuthReq(http.MethodPost, "/api/boxes", `{"box_number":901,"title":"Kitchen Linens","category_room":"Kitchen"}`)
	if recBox.Code != http.StatusCreated {
		t.Fatalf("create box failed: %d %s", recBox.Code, recBox.Body.String())
	}
	recItem := doAuthReq(http.MethodPost, "/api/boxes/901/items", `{"name":"Green tablecloth","quantity":1,"color_details":"emerald green"}`)
	if recItem.Code != http.StatusCreated {
		t.Fatalf("add item failed: %d %s", recItem.Code, recItem.Body.String())
	}
	recSearch := doAuthReq(http.MethodGet, "/api/search?q=tablecloth", "")
	if recSearch.Code != http.StatusOK || !strings.Contains(recSearch.Body.String(), "Kitchen Linens") {
		t.Fatalf("search failed: %d %s", recSearch.Code, recSearch.Body.String())
	}

	// 3. Mint PAT via mwap Settings API + verify MCP initialize (icons) & ui:// resources & search_inventory
	recPAT := doAuthReq(http.MethodPost, "/api/settings/mcp/pats", `{"name":"ci-pat","scopes":["read","write"]}`)
	if recPAT.Code != http.StatusCreated {
		t.Fatalf("create PAT failed: %d %s", recPAT.Code, recPAT.Body.String())
	}
	var patResp struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(recPAT.Body).Decode(&patResp)
	if !strings.HasPrefix(patResp.Token, "boxes_pat_") {
		t.Fatalf("expected boxes_pat_ prefix, got %q", patResp.Token)
	}

	callMCP := func(body string) map[string]any {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp", strings.NewReader(body))
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Authorization", "Bearer "+patResp.Token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP call failed: %d %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	initOut := callMCP(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	info := initOut["result"].(map[string]any)["serverInfo"].(map[string]any)
	if info["name"] != "boxes" || info["title"] != "Boxes" {
		t.Fatalf("unexpected serverInfo: %+v", info)
	}
	if icons, ok := info["icons"].([]any); !ok || len(icons) < 2 {
		t.Fatalf("expected Boxes icons in serverInfo: %+v", info)
	}

	resRead := callMCP(`{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"ui://boxes/box-card.html"}}`)
	contents := resRead["result"].(map[string]any)["contents"].([]any)
	if len(contents) != 1 || !strings.Contains(contents[0].(map[string]any)["text"].(string), "<!doctype html>") {
		t.Fatalf("ui:// box-card.html missing: %+v", resRead)
	}

	getBoxOut := callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_box","arguments":{"box_ref":"901"}}}`)
	sc := getBoxOut["result"].(map[string]any)["structuredContent"].(map[string]any)
	if sc["title"] != "Kitchen Linens" {
		t.Fatalf("unexpected get_box structuredContent: %+v", sc)
	}

	// Clean up test box
	_ = doAuthReq(http.MethodDelete, "/api/boxes/901", "")
}

func TestBrandingAssetsUnauthenticated(t *testing.T) {
	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":             "boxes",
			"APP_NAME":             "Boxes",
			"APP_PUBLIC_ORIGIN":    "https://boxes.example.com",
			"APP_SESSION_KEY":      strings.Repeat("k", 32),
			"GOOGLE_CLIENT_ID":     "gid",
			"GOOGLE_CLIENT_SECRET": "gsec",
			"AUTH_ALLOWED_EMAILS":  "alice@example.com",
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}

	authStore := auth.NewMemoryStore()
	authSvc := auth.NewService(cfg, authStore, nil)
	mcpSrv := mcp.NewServer(cfg, mcp.NewMemoryStore(), authSvc, authStore)
	domSvc := NewService(nil, cfg, Options{}, nil)
	domSvc.RegisterMCP(mcpSrv)

	mux := http.NewServeMux()
	authSvc.RegisterRoutes(mux)
	mcpSrv.RegisterRoutes(mux)
	domSvc.RegisterRoutes(mux, authSvc)

	handler := server.NewHandler(server.Options{
		Config:          cfg,
		Mux:             mux,
		WebFS:           os.DirFS("../../web/static"),
		ExtraCSRFExempt: []string{"/api/uploads/t/"},
	})

	assets := []struct {
		path        string
		wantCTPrefx string
	}{
		{"/logo.svg", "image/svg+xml"},
		{"/favicon.svg", "image/svg+xml"},
		{"/favicon.ico", "image/"},
		{"/apple-touch-icon.png", "image/png"},
		{"/mcp-icon.png", "image/png"},
		{"/icon-192.png", "image/png"},
		{"/icon-512.png", "image/png"},
		{"/manifest.webmanifest", ""},
	}
	for _, tc := range assets {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "https://boxes.example.com"+tc.path, nil)
		req.Host = "boxes.example.com"
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d", tc.path, rec.Code)
		}
		ct := rec.Header().Get("Content-Type")
		if strings.HasPrefix(ct, "text/html") {
			t.Fatalf("GET %s fell through to HTML (%q)", tc.path, ct)
		}
		if tc.wantCTPrefx != "" && !strings.HasPrefix(ct, tc.wantCTPrefx) {
			t.Fatalf("GET %s expected Content-Type prefix %q, got %q", tc.path, tc.wantCTPrefx, ct)
		}
	}
}

func TestSSOHandoffTurnstileAndMCPGateway(t *testing.T) {
	// Mock Cloudflare Turnstile verification endpoint.
	turnstileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		ok := r.FormValue("response") == "valid-turnstile-token"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": ok})
	}))
	defer turnstileSrv.Close()

	// Mock trusted SSO issuer (hub.example.com) serving /.well-known/jwks.json.
	ssoSigner, err := auth.NewSSOSigner("https://hub.example.com", []byte(strings.Repeat("h", 32)))
	if err != nil {
		t.Fatal(err)
	}
	ssoJWKSMux := http.NewServeMux()
	ssoJWKSMux.HandleFunc("GET /.well-known/jwks.json", ssoSigner.HandleJWKS)
	ssoJWKSSrv := httptest.NewServer(ssoJWKSMux)
	defer ssoJWKSSrv.Close()

	// Mock MCP Gateway JWKS issuer (mcp.example.com).
	gwSigner, err := mcp.NewGatewaySigner("https://mcp.example.com", []byte(strings.Repeat("g", 32)))
	if err != nil {
		t.Fatal(err)
	}
	gwJWKSMux := http.NewServeMux()
	gwJWKSMux.HandleFunc("GET /.well-known/jwks.json", gwSigner.HandleJWKS)
	gwJWKSSrv := httptest.NewServer(gwJWKSMux)
	defer gwJWKSSrv.Close()

	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":                 "boxes",
			"APP_NAME":                 "Boxes",
			"APP_PUBLIC_ORIGIN":        "https://boxes.example.com",
			"APP_SESSION_KEY":          strings.Repeat("b", 32),
			"GOOGLE_CLIENT_ID":         "google-cid",
			"GOOGLE_CLIENT_SECRET":     "google-secret",
			"AUTH_ALLOWED_EMAILS":      "alice@example.com",
			"AUTH_ADMIN_EMAILS":        "alice@example.com",
			"AUTH_SSO_TRUSTED_ISSUERS": "https://hub.example.com",
			"AUTH_SSO_APPS":            "hub=https://hub.example.com|Hub,boxes=https://boxes.example.com|Boxes",
			"TURNSTILE_SITE_KEY":       "ts-site-key",
			"TURNSTILE_SECRET_KEY":     "ts-secret-key",
			"TURNSTILE_VERIFY_URL":     turnstileSrv.URL,
			"MCP_GATEWAY_ISSUER":       "https://mcp.example.com",
			"MCP_GATEWAY_JWKS_URL":     gwJWKSSrv.URL + "/.well-known/jwks.json",
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}

	authStore := auth.NewMemoryStore()
	authSvc := auth.NewService(cfg, authStore, nil)
	authSvc.SSOVerifier().SetIssuerJWKSURL("https://hub.example.com", ssoJWKSSrv.URL+"/.well-known/jwks.json")

	mcpSrv := mcp.NewServer(cfg, mcp.NewMemoryStore(), authSvc, authStore)
	mcpSrv.SetGatewayHTTPClient(gwJWKSSrv.Client())
	domSvc := NewService(nil, cfg, Options{}, nil)
	domSvc.RegisterMCP(mcpSrv)

	mux := http.NewServeMux()
	authSvc.RegisterRoutes(mux)
	mcpSrv.RegisterRoutes(mux)
	domSvc.RegisterRoutes(mux, authSvc)

	handler := server.NewHandler(server.Options{
		Config:          cfg,
		Mux:             mux,
		ExtraCSRFExempt: []string{"/api/uploads/t/"},
	})

	// 1. /auth/config & unauthenticated /api/me advertise Turnstile & SSO without auth.
	recCfg := httptest.NewRecorder()
	handler.ServeHTTP(recCfg, httptest.NewRequest(http.MethodGet, "https://boxes.example.com/auth/config", nil))
	if recCfg.Code != http.StatusOK {
		t.Fatalf("/auth/config failed: %d", recCfg.Code)
	}
	var authCfg struct {
		TurnstileEnabled bool   `json:"turnstile_enabled"`
		TurnstileSiteKey string `json:"turnstile_site_key"`
		SSOEnabled       bool   `json:"sso_enabled"`
	}
	if err := json.Unmarshal(recCfg.Body.Bytes(), &authCfg); err != nil {
		t.Fatal(err)
	}
	if !authCfg.TurnstileEnabled || authCfg.TurnstileSiteKey != "ts-site-key" || !authCfg.SSOEnabled {
		t.Fatalf("unexpected /auth/config: %+v", authCfg)
	}

	// 2. Turnstile-safe redirect on unauthenticated GET /auth/google/start & /authorize,
	// fail-closed 403 on POST /auth/google/start without token, and 302 to Google with valid token.
	recGetNoTS := httptest.NewRecorder()
	handler.ServeHTTP(recGetNoTS, httptest.NewRequest(http.MethodGet, "https://boxes.example.com/auth/google/start?next=/locations", nil))
	if recGetNoTS.Code != http.StatusFound || recGetNoTS.Header().Get("Location") != "/?next=%2Flocations" {
		t.Fatalf("expected 302 to /?next=%%2Flocations on GET /auth/google/start without Turnstile token, got %d loc=%q", recGetNoTS.Code, recGetNoTS.Header().Get("Location"))
	}

	recAuthzNoSession := httptest.NewRecorder()
	handler.ServeHTTP(recAuthzNoSession, httptest.NewRequest(http.MethodGet, "https://boxes.example.com/authorize?client_id=test&redirect_uri=https://client.example.com/cb&response_type=code&code_challenge=abc&code_challenge_method=S256", nil))
	if recAuthzNoSession.Code != http.StatusFound || !strings.HasPrefix(recAuthzNoSession.Header().Get("Location"), "/?next=%2Fauthorize") {
		t.Fatalf("expected 302 to /?next=%%2Fauthorize... on unauthenticated GET /authorize with Turnstile enabled, got %d loc=%q", recAuthzNoSession.Code, recAuthzNoSession.Header().Get("Location"))
	}

	reqPostNoTS := httptest.NewRequest(http.MethodPost, "https://boxes.example.com/auth/google/start", strings.NewReader("next=%2Flocations"))
	reqPostNoTS.Host = "boxes.example.com"
	reqPostNoTS.Header.Set("Origin", "https://boxes.example.com")
	reqPostNoTS.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recPostNoTS := httptest.NewRecorder()
	handler.ServeHTTP(recPostNoTS, reqPostNoTS)
	if recPostNoTS.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on POST /auth/google/start without Turnstile token, got %d", recPostNoTS.Code)
	}

	form := url.Values{
		"next":                  {"/locations"},
		"cf-turnstile-response": {"valid-turnstile-token"},
	}
	reqWithTS := httptest.NewRequest(http.MethodPost, "https://boxes.example.com/auth/google/start", strings.NewReader(form.Encode()))
	reqWithTS.Host = "boxes.example.com"
	reqWithTS.Header.Set("Origin", "https://boxes.example.com")
	reqWithTS.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recWithTS := httptest.NewRecorder()
	handler.ServeHTTP(recWithTS, reqWithTS)
	if recWithTS.Code != http.StatusFound || !strings.HasPrefix(recWithTS.Header().Get("Location"), "https://accounts.google.com/") {
		t.Fatalf("expected 302 to Google with valid Turnstile token, got %d loc=%q", recWithTS.Code, recWithTS.Header().Get("Location"))
	}

	// 3. Turnstile MUST NOT gate /.well-known/*, /mcp, /register, /token, or /healthz.
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server", "/.well-known/jwks.json", "/healthz"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://boxes.example.com"+path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200 (exempt from Turnstile), got %d", path, rec.Code)
		}
	}
	recMCPUnauth := httptest.NewRecorder()
	reqMCPUnauth := httptest.NewRequest(http.MethodPost, "https://boxes.example.com/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	reqMCPUnauth.Host = "boxes.example.com"
	handler.ServeHTTP(recMCPUnauth, reqMCPUnauth)
	if recMCPUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("POST /mcp unauth expected 401 (not Turnstile 403), got %d", recMCPUnauth.Code)
	}
	for _, path := range []string{"/register", "/token"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "https://boxes.example.com"+path, strings.NewReader(`{}`))
		req.Host = "boxes.example.com"
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusForbidden {
			t.Fatalf("POST %s must not return Turnstile 403, got 403: %s", path, rec.Body.String())
		}
	}

	// 4. Valid Ed25519 SSO handoff logs in allowlisted user, exposes sso_apps on /api/me, and rejects replay.
	handoffTok, err := ssoSigner.MintHandoffToken("https://boxes.example.com", "google-sub-alice", "alice@example.com", "Alice", 45*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	handoffQuery := "/auth/sso/handoff?token=" + url.QueryEscape(handoffTok) + "&next=" + url.QueryEscape("/labels")
	recHandoff := httptest.NewRecorder()
	handler.ServeHTTP(recHandoff, httptest.NewRequest(http.MethodGet, "https://boxes.example.com"+handoffQuery, nil))
	if recHandoff.Code != http.StatusSeeOther || recHandoff.Header().Get("Location") != "/labels" {
		t.Fatalf("SSO handoff expected 303 -> /labels, got %d loc=%q body=%s", recHandoff.Code, recHandoff.Header().Get("Location"), recHandoff.Body.String())
	}
	var sessCookie *http.Cookie
	for _, c := range recHandoff.Result().Cookies() {
		if c.Name == "__Host-boxes_session" {
			sessCookie = c
		}
	}
	if sessCookie == nil {
		t.Fatal("missing __Host-boxes_session cookie after SSO handoff")
	}

	// Replaying the same single-use JTI must fail with 401.
	recReplay := httptest.NewRecorder()
	handler.ServeHTTP(recReplay, httptest.NewRequest(http.MethodGet, "https://boxes.example.com"+handoffQuery, nil))
	if recReplay.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on SSO handoff replay, got %d", recReplay.Code)
	}

	// Authenticated /api/me includes backend SSO status & configured sso_apps.
	reqMe := httptest.NewRequest(http.MethodGet, "https://boxes.example.com/api/me", nil)
	reqMe.AddCookie(sessCookie)
	recMe := httptest.NewRecorder()
	handler.ServeHTTP(recMe, reqMe)
	if recMe.Code != http.StatusOK {
		t.Fatalf("authenticated /api/me failed: %d", recMe.Code)
	}
	var meOut struct {
		Authenticated bool             `json:"authenticated"`
		SSOApps       []map[string]any `json:"sso_apps"`
	}
	if err := json.Unmarshal(recMe.Body.Bytes(), &meOut); err != nil {
		t.Fatal(err)
	}
	if !meOut.Authenticated || len(meOut.SSOApps) != 2 {
		t.Fatalf("expected authenticated /api/me with 2 sso_apps, got %+v", meOut)
	}

	// 5. MCP_GATEWAY_ISSUER signed JWT works on /mcp and advertises Section 4.3 icons (/mcp-icon.png, /logo.svg).
	gwTok, err := gwSigner.MintAssertion("https://boxes.example.com/mcp", "google-sub-alice", "alice@example.com", "Alice", "gemini-client", []string{mcp.ScopeRead}, 60*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	reqGW := httptest.NewRequest(http.MethodPost, "https://boxes.example.com/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	reqGW.Host = "boxes.example.com"
	reqGW.Header.Set("Content-Type", "application/json")
	reqGW.Header.Set("Authorization", "Bearer "+gwTok)
	recGW := httptest.NewRecorder()
	handler.ServeHTTP(recGW, reqGW)
	if recGW.Code != http.StatusOK {
		t.Fatalf("MCP Gateway initialize failed: %d %s", recGW.Code, recGW.Body.String())
	}
	if !strings.Contains(recGW.Body.String(), "/mcp-icon.png") || !strings.Contains(recGW.Body.String(), "/logo.svg") {
		t.Fatalf("expected /mcp-icon.png and /logo.svg in serverInfo.icons, got %s", recGW.Body.String())
	}
}

func TestProfileAvatarAndDefaultRole(t *testing.T) {
	ssoSigner, err := auth.NewSSOSigner("https://hub.example.com", []byte(strings.Repeat("h", 32)))
	if err != nil {
		t.Fatal(err)
	}
	ssoJWKSMux := http.NewServeMux()
	ssoJWKSMux.HandleFunc("GET /.well-known/jwks.json", ssoSigner.HandleJWKS)
	ssoJWKSSrv := httptest.NewServer(ssoJWKSMux)
	defer ssoJWKSSrv.Close()

	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":                 "boxes",
			"APP_NAME":                 "Boxes",
			"APP_PUBLIC_ORIGIN":        "https://boxes.example.com",
			"APP_SESSION_KEY":          strings.Repeat("p", 32),
			"GOOGLE_CLIENT_ID":         "google-cid",
			"GOOGLE_CLIENT_SECRET":     "google-secret",
			"AUTH_ALLOWED_EMAILS":      "first@example.com,second@example.com",
			"AUTH_DEFAULT_ROLE":        "member",
			"AUTH_PROFILE_FIELDS":      "about_me,phone,address",
			"AUTH_SSO_TRUSTED_ISSUERS": "https://hub.example.com",
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}

	authStore := auth.NewMemoryStore()
	authSvc := auth.NewService(cfg, authStore, nil)
	authSvc.SSOVerifier().SetIssuerJWKSURL("https://hub.example.com", ssoJWKSSrv.URL+"/.well-known/jwks.json")

	mux := http.NewServeMux()
	authSvc.RegisterRoutes(mux)
	handler := server.NewHandler(server.Options{
		Config: cfg,
		Mux:    mux,
	})

	loginViaSSO := func(sub, email, name string) *http.Cookie {
		tok, err := ssoSigner.MintHandoffToken("https://boxes.example.com", sub, email, name, 45*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://boxes.example.com/auth/sso/handoff?token="+url.QueryEscape(tok), nil))
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("handoff for %s failed: %d %s", email, rec.Code, rec.Body.String())
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == "__Host-boxes_session" {
				return c
			}
		}
		t.Fatalf("missing session cookie for %s", email)
		return nil
	}

	// 1. First user bootstraps as admin; second brand-new user receives AUTH_DEFAULT_ROLE=member.
	firstCookie := loginViaSSO("sub-first", "first@example.com", "First User")
	secondCookie := loginViaSSO("sub-second", "second@example.com", "Second User")

	fetchMe := func(c *http.Cookie) map[string]any {
		req := httptest.NewRequest(http.MethodGet, "https://boxes.example.com/api/me", nil)
		req.AddCookie(c)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("/api/me failed: %d", rec.Code)
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	firstMe := fetchMe(firstCookie)
	if firstMe["user"].(map[string]any)["role"] != "admin" {
		t.Fatalf("expected first user role=admin, got %+v", firstMe["user"])
	}
	secondMe := fetchMe(secondCookie)
	if secondMe["user"].(map[string]any)["role"] != "member" {
		t.Fatalf("expected second user role=member, got %+v", secondMe["user"])
	}
	pf := firstMe["profile_fields"].(map[string]any)
	if pf["about_me"] != true || pf["phone"] != true || pf["address"] != true || pf["timezone"] != false {
		t.Fatalf("unexpected profile_fields: %+v", pf)
	}

	// 2. PATCH /api/me/profile rejects disabled timezone (400) and updates enabled fields (200).
	reqBadPatch := httptest.NewRequest(http.MethodPatch, "https://boxes.example.com/api/me/profile", strings.NewReader(`{"timezone":"UTC"}`))
	reqBadPatch.Host = "boxes.example.com"
	reqBadPatch.Header.Set("Origin", "https://boxes.example.com")
	reqBadPatch.Header.Set("Content-Type", "application/json")
	reqBadPatch.AddCookie(firstCookie)
	recBadPatch := httptest.NewRecorder()
	handler.ServeHTTP(recBadPatch, reqBadPatch)
	if recBadPatch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disabled timezone field, got %d %s", recBadPatch.Code, recBadPatch.Body.String())
	}

	reqPatch := httptest.NewRequest(http.MethodPatch, "https://boxes.example.com/api/me/profile", strings.NewReader(`{"display_name":"Alex M","about_me":"Packing expert","phone":"555-0100","address":"123 Main St"}`))
	reqPatch.Host = "boxes.example.com"
	reqPatch.Header.Set("Origin", "https://boxes.example.com")
	reqPatch.Header.Set("Content-Type", "application/json")
	reqPatch.AddCookie(firstCookie)
	recPatch := httptest.NewRecorder()
	handler.ServeHTTP(recPatch, reqPatch)
	if recPatch.Code != http.StatusOK {
		t.Fatalf("PATCH /api/me/profile failed: %d %s", recPatch.Code, recPatch.Body.String())
	}
	var profResp struct {
		DisplayName string            `json:"display_name"`
		Profile     map[string]string `json:"profile"`
	}
	if err := json.Unmarshal(recPatch.Body.Bytes(), &profResp); err != nil {
		t.Fatal(err)
	}
	if profResp.DisplayName != "Alex M" || profResp.Profile["about_me"] != "Packing expert" || profResp.Profile["phone"] != "555-0100" || profResp.Profile["address"] != "123 Main St" {
		t.Fatalf("unexpected profile patch response: %+v", profResp)
	}

	// 3. POST /api/me/avatar -> GET /api/users/{id}/avatar -> DELETE /api/me/avatar.
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, err := mw.CreateFormFile("file", "avatar.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(makeTestJPEG(t, 128, 128, color.RGBA{R: 15, G: 118, B: 110, A: 255})); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()

	reqAvatar := httptest.NewRequest(http.MethodPost, "https://boxes.example.com/api/me/avatar", &mpBuf)
	reqAvatar.Host = "boxes.example.com"
	reqAvatar.Header.Set("Origin", "https://boxes.example.com")
	reqAvatar.Header.Set("Content-Type", mw.FormDataContentType())
	reqAvatar.AddCookie(firstCookie)
	recAvatar := httptest.NewRecorder()
	handler.ServeHTTP(recAvatar, reqAvatar)
	if recAvatar.Code != http.StatusOK {
		t.Fatalf("POST /api/me/avatar failed: %d %s", recAvatar.Code, recAvatar.Body.String())
	}
	var avResp struct {
		AvatarURL string `json:"avatar_url"`
	}
	_ = json.Unmarshal(recAvatar.Body.Bytes(), &avResp)
	if !strings.HasPrefix(avResp.AvatarURL, "/api/users/") {
		t.Fatalf("expected /api/users/... avatar_url, got %q", avResp.AvatarURL)
	}

	reqGetAv := httptest.NewRequest(http.MethodGet, "https://boxes.example.com"+avResp.AvatarURL, nil)
	reqGetAv.AddCookie(firstCookie)
	recGetAv := httptest.NewRecorder()
	handler.ServeHTTP(recGetAv, reqGetAv)
	if recGetAv.Code != http.StatusOK || !strings.HasPrefix(recGetAv.Header().Get("Content-Type"), "image/jpeg") {
		t.Fatalf("GET %s expected 200 image/jpeg, got %d %q", avResp.AvatarURL, recGetAv.Code, recGetAv.Header().Get("Content-Type"))
	}

	reqDelAv := httptest.NewRequest(http.MethodDelete, "https://boxes.example.com/api/me/avatar", nil)
	reqDelAv.Host = "boxes.example.com"
	reqDelAv.Header.Set("Origin", "https://boxes.example.com")
	reqDelAv.AddCookie(firstCookie)
	recDelAv := httptest.NewRecorder()
	handler.ServeHTTP(recDelAv, reqDelAv)
	if recDelAv.Code != http.StatusOK {
		t.Fatalf("DELETE /api/me/avatar failed: %d %s", recDelAv.Code, recDelAv.Body.String())
	}

	// 4. Mobile PWA OAuth callback recovery: expired/replayed callback redirects cleanly instead of trapping user.
	recUnauthCB := httptest.NewRecorder()
	handler.ServeHTTP(recUnauthCB, httptest.NewRequest(http.MethodGet, "https://boxes.example.com/auth/google/callback?state=expired&code=abc", nil))
	if recUnauthCB.Code != http.StatusSeeOther || !strings.HasPrefix(recUnauthCB.Header().Get("Location"), "/?auth_error=") {
		t.Fatalf("expected 303 /?auth_error=... on unauthenticated expired callback, got %d loc=%q", recUnauthCB.Code, recUnauthCB.Header().Get("Location"))
	}

	reqAuthCB := httptest.NewRequest(http.MethodGet, "https://boxes.example.com/auth/google/callback?state=replayed&code=abc", nil)
	reqAuthCB.AddCookie(firstCookie)
	recAuthCB := httptest.NewRecorder()
	handler.ServeHTTP(recAuthCB, reqAuthCB)
	if recAuthCB.Code != http.StatusSeeOther || recAuthCB.Header().Get("Location") != "/" {
		t.Fatalf("expected 303 / on authenticated duplicate callback, got %d loc=%q", recAuthCB.Code, recAuthCB.Header().Get("Location"))
	}
}

func TestAudioMIMENormalizationAndDetection(t *testing.T) {
	kindCases := []struct {
		ctype string
		fname string
		want  string
	}{
		{"audio/webm;codecs=opus", "voice-note.webm", "audio"},
		{"audio/webm", "clip.webm", "audio"},
		{"audio/mp4", "memo.m4a", "audio"},
		{"audio/x-m4a", "recording.m4a", "audio"},
		{"audio/mpeg", "note.mp3", "audio"},
		{"audio/wav", "clip.wav", "audio"},
		{"audio/ogg;codecs=opus", "note.ogg", "audio"},
		{"application/octet-stream", "shared-voice.m4a", "audio"},
		{"video/webm", "walkthrough.webm", "video"},
		{"video/mp4", "box.mp4", "video"},
		{"image/jpeg", "box.jpg", "photo"},
	}
	for _, tc := range kindCases {
		if got := detectMediaKind(tc.ctype, tc.fname); got != tc.want {
			t.Fatalf("detectMediaKind(%q, %q) = %q, want %q", tc.ctype, tc.fname, got, tc.want)
		}
	}

	mimeCases := []struct {
		raw      string
		fname    string
		wantMIME string
		wantExt  string
	}{
		{"audio/webm;codecs=opus", "rec.webm", "audio/webm", "webm"},
		{"audio/x-m4a", "voice.m4a", "audio/mp4", "m4a"},
		{"audio/mp3", "note.mp3", "audio/mpeg", "mp3"},
		{"audio/x-wav", "clip.wav", "audio/wav", "wav"},
		{"audio/ogg;codecs=opus", "voice.ogg", "audio/ogg", "ogg"},
	}
	for _, tc := range mimeCases {
		gotMIME, gotExt := NormalizeAudioMIME(tc.raw, tc.fname)
		if gotMIME != tc.wantMIME || gotExt != tc.wantExt {
			t.Fatalf("NormalizeAudioMIME(%q, %q) = (%q, %q), want (%q, %q)", tc.raw, tc.fname, gotMIME, gotExt, tc.wantMIME, tc.wantExt)
		}
	}
}

func TestProcessAudioFile(t *testing.T) {
	st, err := NewMediaStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tmp, err := os.CreateTemp(t.TempDir(), "voice-*.m4a")
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("fake-m4a-audio-bytes-for-storage-test")
	if _, err := tmp.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = tmp.Close()

	proc, err := ProcessAudioFile(context.Background(), st, tmp.Name(), "audio/x-m4a", "voice.m4a")
	if err != nil {
		t.Fatal(err)
	}
	if proc.MIMEType != "audio/mp4" || proc.ByteSize != int64(len(payload)) || !strings.HasSuffix(proc.RelPath, ".m4a") {
		t.Fatalf("unexpected ProcessedAudio: %+v", proc)
	}
	full, err := st.ResolveRel(proc.RelPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(full)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("stored audio mismatch: err=%v got=%q", err, string(got))
	}
}

func TestPostgresDirectBoxAudioAndPendingImport(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping Postgres direct/audio/pending integration test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var mockGeminiJSON string
	var lastSeenMIME string
	geminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Contents []struct {
				Parts []struct {
					InlineData *struct {
						MIMEType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"contents"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Contents) > 0 && len(req.Contents[0].Parts) > 0 && req.Contents[0].Parts[0].InlineData != nil {
			lastSeenMIME = req.Contents[0].Parts[0].InlineData.MIMEType
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{
					"content": map[string]any{
						"parts": []map[string]any{
							{"text": mockGeminiJSON},
						},
					},
				},
			},
		})
	}))
	defer geminiSrv.Close()

	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":          "boxes",
			"APP_NAME":          "Boxes",
			"APP_PUBLIC_ORIGIN": "http://127.0.0.1:8080",
			"APP_SESSION_KEY":   strings.Repeat("z", 32),
			"AUTH_DEV_LOGIN":    "1",
			"DATABASE_URL":      dsn,
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}
	storage, err := NewMediaStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	domSvc := NewService(pool, cfg, Options{
		MaxUploadBytes: 64 << 20,
		GeminiAPIKey:   "test-gemini-key",
		GeminiModel:    "gemini-test",
		AIAutoAnalyze:  true,
	}, storage)
	domSvc.Analyzer.SetAPIBase(geminiSrv.URL)
	defer domSvc.Close()

	authStore := auth.NewPostgresStore(pool)
	authSvc := auth.NewService(cfg, authStore, nil)
	mux := http.NewServeMux()
	authSvc.RegisterRoutes(mux)
	domSvc.RegisterRoutes(mux, authSvc)

	handler := server.NewHandler(server.Options{
		Config:          cfg,
		Mux:             mux,
		ExtraCSRFExempt: []string{"/api/uploads/t/"},
	})

	// Dev login
	recLogin := httptest.NewRecorder()
	handler.ServeHTTP(recLogin, httptest.NewRequest(http.MethodPost, "/auth/dev/login", strings.NewReader(`{"email":"audio-tester@localhost"}`)))
	if recLogin.Code != http.StatusOK {
		t.Fatalf("dev login failed: %d %s", recLogin.Code, recLogin.Body.String())
	}
	cookies := recLogin.Result().Cookies()

	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, strings.NewReader(body))
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	uploadMultipart := func(path, filename, contentType string, fileBytes []byte, fields map[string]string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		hdr := make(map[string][]string)
		hdr["Content-Disposition"] = []string{`form-data; name="file"; filename="` + filename + `"`}
		hdr["Content-Type"] = []string{contentType}
		part, err := mw.CreatePart(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(fileBytes); err != nil {
			t.Fatal(err)
		}
		_ = mw.Close()

		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080"+path, &buf)
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.Header.Set("Content-Type", mw.FormDataContentType())
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	countBoxes := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM box`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Create target existing box #911
	recBox := doJSON(http.MethodPost, "/api/boxes", `{"box_number":911,"title":"Kitchen Appliances","category_room":"Kitchen"}`)
	if recBox.Code != http.StatusCreated {
		t.Fatalf("create box #911 failed: %d %s", recBox.Code, recBox.Body.String())
	}
	var box911 BoxDetail
	_ = json.Unmarshal(recBox.Body.Bytes(), &box911)
	var createdMediaIDs []int64
	var createdBoxIDs = []int64{box911.ID}
	defer func() {
		for _, mid := range createdMediaIDs {
			_ = domSvc.DeleteMedia(ctx, mid)
		}
		for _, bid := range createdBoxIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM box WHERE id = $1`, bid)
		}
	}()

	boxesBefore := countBoxes()

	// 1. Direct audio import into existing box_id (bypasses box guessing, zero duplicate box created)
	mockGeminiJSON = `{
		"detected_scope": "box",
		"box_number": null,
		"box_title": "Different AI Title That Must Not Overwrite",
		"category_room": "Kitchen",
		"caption": "Spoken list of kitchen appliances",
		"transcript": "Putting the stand mixer and two immersion blenders in here.",
		"items": [
			{"name": "Stand mixer", "quantity": 1, "color_details": "red", "category": "appliances", "notes": ""},
			{"name": "Immersion blender", "quantity": 2, "color_details": "steel", "category": "appliances", "notes": ""}
		]
	}`
	audioBytes := []byte("OggS-or-webm-mock-audio-payload")
	recDirect := uploadMultipart("/api/media/upload?sync=1", "voice-note.webm", "audio/webm;codecs=opus", audioBytes, map[string]string{
		"box_id": strings.TrimSpace(jsonInt64(box911.ID)),
	})
	if recDirect.Code != http.StatusCreated {
		t.Fatalf("direct audio upload failed: %d %s", recDirect.Code, recDirect.Body.String())
	}
	var directResp struct {
		Media MediaAsset `json:"media"`
	}
	_ = json.Unmarshal(recDirect.Body.Bytes(), &directResp)
	createdMediaIDs = append(createdMediaIDs, directResp.Media.ID)

	if directResp.Media.MediaKind != "audio" || directResp.Media.MIMEType != "audio/webm" {
		t.Fatalf("expected audio/webm media, got %+v", directResp.Media)
	}
	if lastSeenMIME != "audio/webm" {
		t.Fatalf("expected Gemini inlineData mimeType audio/webm, got %q", lastSeenMIME)
	}
	if directResp.Media.BoxID == nil || *directResp.Media.BoxID != box911.ID || directResp.Media.AIStatus != "done" {
		t.Fatalf("expected direct box attach done on box %d, got box_id=%v status=%q", box911.ID, directResp.Media.BoxID, directResp.Media.AIStatus)
	}
	if gotCount := countBoxes(); gotCount != boxesBefore {
		t.Fatalf("direct add-to-box must NOT create duplicate box: before=%d after=%d", boxesBefore, gotCount)
	}

	// Verify items landed in box #911 and original title preserved
	det911, err := domSvc.GetBoxDetail(ctx, box911.ID)
	if err != nil {
		t.Fatal(err)
	}
	if det911.Title != "Kitchen Appliances" || len(det911.Items) != 2 {
		t.Fatalf("expected preserved title & 2 items on box #911, got title=%q items=%+v", det911.Title, det911.Items)
	}

	// Verify binary audio streaming works
	reqFile := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+*directResp.Media.FileURL, nil)
	for _, c := range cookies {
		reqFile.AddCookie(c)
	}
	recFile := httptest.NewRecorder()
	handler.ServeHTTP(recFile, reqFile)
	if recFile.Code != http.StatusOK || recFile.Header().Get("Content-Type") != "audio/webm" || !bytes.Equal(recFile.Body.Bytes(), audioBytes) {
		t.Fatalf("serve audio failed: code=%d ct=%q body=%q", recFile.Code, recFile.Header().Get("Content-Type"), recFile.Body.String())
	}

	// 2. Audio MIME acceptance check across m4a, mp3, wav, ogg (auto_analyze=false)
	for _, tc := range []struct {
		fname    string
		ct       string
		wantMIME string
	}{
		{"memo.m4a", "audio/x-m4a", "audio/mp4"},
		{"memo.mp3", "audio/mpeg", "audio/mpeg"},
		{"memo.wav", "audio/wav", "audio/wav"},
		{"memo.ogg", "audio/ogg", "audio/ogg"},
	} {
		rec := uploadMultipart("/api/media/upload", tc.fname, tc.ct, []byte("mock-audio-data-"+tc.fname), map[string]string{
			"scope":        "inbox",
			"auto_analyze": "false",
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload %s (%s) failed: %d %s", tc.fname, tc.ct, rec.Code, rec.Body.String())
		}
		var out struct {
			Media MediaAsset `json:"media"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		createdMediaIDs = append(createdMediaIDs, out.Media.ID)
		if out.Media.MediaKind != "audio" || out.Media.MIMEType != tc.wantMIME {
			t.Fatalf("upload %s got kind=%q mime=%q, want audio / %q", tc.fname, out.Media.MediaKind, out.Media.MIMEType, tc.wantMIME)
		}
	}

	// 3. Unknown-box audio import -> lands in needs_box_assignment (NO box auto-created!)
	mockGeminiJSON = `{
		"detected_scope": "box",
		"box_number": null,
		"box_title": "Winter Gear",
		"category_room": "Hall Closet",
		"location_name": "Garage Shelf",
		"is_fragile": false,
		"is_priority": true,
		"caption": "Winter coats and scarves",
		"transcript": "Two wool scarves and a navy winter parka.",
		"items": [
			{"name": "Winter parka", "quantity": 1, "color_details": "navy", "category": "clothing", "notes": ""},
			{"name": "Wool scarf", "quantity": 2, "color_details": "plaid", "category": "clothing", "notes": ""}
		]
	}`
	recUnknown := uploadMultipart("/api/media/upload?sync=1", "closet-memo.m4a", "audio/mp4", []byte("mock-m4a-winter"), map[string]string{
		"scope": "inbox",
	})
	if recUnknown.Code != http.StatusCreated {
		t.Fatalf("unknown-box upload failed: %d %s", recUnknown.Code, recUnknown.Body.String())
	}
	var unkResp struct {
		Media MediaAsset `json:"media"`
	}
	_ = json.Unmarshal(recUnknown.Body.Bytes(), &unkResp)
	createdMediaIDs = append(createdMediaIDs, unkResp.Media.ID)

	if unkResp.Media.AIStatus != "needs_box_assignment" || unkResp.Media.BoxID != nil {
		t.Fatalf("expected needs_box_assignment with nil box_id, got status=%q box_id=%v", unkResp.Media.AIStatus, unkResp.Media.BoxID)
	}
	if unkResp.Media.AIPendingImport == nil || len(unkResp.Media.AIPendingImport.Items) != 2 || unkResp.Media.AIPendingImport.SuggestedTitle != "Winter Gear" {
		t.Fatalf("expected persisted pending import payload, got %+v", unkResp.Media.AIPendingImport)
	}
	if gotCount := countBoxes(); gotCount != boxesBefore {
		t.Fatalf("unknown-box import must NOT auto-create box: before=%d after=%d", boxesBefore, gotCount)
	}

	// Verify pending-box endpoint lists it
	recPending := doJSON(http.MethodGet, "/api/media/pending-box", "")
	if recPending.Code != http.StatusOK || !strings.Contains(recPending.Body.String(), "Winter parka") {
		t.Fatalf("GET /api/media/pending-box failed: %d %s", recPending.Code, recPending.Body.String())
	}

	// 4. Resolve pending import to EXISTING box #911
	recAssignExist := doJSON(http.MethodPost, "/api/media/"+jsonInt64(unkResp.Media.ID)+"/assign-box", `{"mode":"existing","box_id":`+jsonInt64(box911.ID)+`}`)
	if recAssignExist.Code != http.StatusOK {
		t.Fatalf("assign to existing box failed: %d %s", recAssignExist.Code, recAssignExist.Body.String())
	}
	var assignExistOut struct {
		Media      MediaAsset `json:"media"`
		Box        BoxDetail  `json:"box"`
		AddedItems []BoxItem  `json:"added_items"`
	}
	_ = json.Unmarshal(recAssignExist.Body.Bytes(), &assignExistOut)
	if assignExistOut.Media.AIStatus != "done" || assignExistOut.Media.BoxID == nil || *assignExistOut.Media.BoxID != box911.ID || assignExistOut.Media.AIPendingImport != nil {
		t.Fatalf("expected resolved media attached to box #911, got %+v", assignExistOut.Media)
	}
	if len(assignExistOut.AddedItems) != 2 || len(assignExistOut.Box.Items) != 4 {
		t.Fatalf("expected 2 added items (4 total on box #911), got added=%d total=%d", len(assignExistOut.AddedItems), len(assignExistOut.Box.Items))
	}
	if gotCount := countBoxes(); gotCount != boxesBefore {
		t.Fatalf("assigning to existing box must not create a new box: before=%d after=%d", boxesBefore, gotCount)
	}

	// 5. Unknown-box photo import -> resolve by CREATING a new box with edited fields
	mockGeminiJSON = `{
		"detected_scope": "box",
		"box_number": null,
		"box_title": "Holiday Lights",
		"category_room": "Attic",
		"caption": "Holiday decorations photo",
		"items": [
			{"name": "String lights", "quantity": 3, "color_details": "warm white", "category": "decor", "notes": ""}
		]
	}`
	recUnknown2 := uploadMultipart("/api/media/upload?sync=1", "holiday.jpg", "image/jpeg", makeTestJPEG(t, 400, 300, color.RGBA{R: 120, G: 40, B: 40, A: 255}), map[string]string{
		"scope": "inbox",
	})
	if recUnknown2.Code != http.StatusCreated {
		t.Fatalf("second unknown-box upload failed: %d %s", recUnknown2.Code, recUnknown2.Body.String())
	}
	var unk2Resp struct {
		Media MediaAsset `json:"media"`
	}
	_ = json.Unmarshal(recUnknown2.Body.Bytes(), &unk2Resp)
	createdMediaIDs = append(createdMediaIDs, unk2Resp.Media.ID)
	if unk2Resp.Media.AIStatus != "needs_box_assignment" {
		t.Fatalf("expected needs_box_assignment for photo, got %q", unk2Resp.Media.AIStatus)
	}

	recAssignNew := doJSON(http.MethodPost, "/api/media/"+jsonInt64(unk2Resp.Media.ID)+"/assign-box", `{
		"mode": "new",
		"title": "Edited Holiday Decor",
		"category_room": "Attic",
		"is_fragile": true,
		"items": [
			{"name": "String lights", "quantity": 4, "color_details": "warm white", "category": "decor", "notes": ""}
		]
	}`)
	if recAssignNew.Code != http.StatusOK {
		t.Fatalf("assign to new box failed: %d %s", recAssignNew.Code, recAssignNew.Body.String())
	}
	var assignNewOut struct {
		Media      MediaAsset `json:"media"`
		Box        BoxDetail  `json:"box"`
		AddedItems []BoxItem  `json:"added_items"`
	}
	_ = json.Unmarshal(recAssignNew.Body.Bytes(), &assignNewOut)
	createdBoxIDs = append(createdBoxIDs, assignNewOut.Box.ID)

	if assignNewOut.Box.Title != "Edited Holiday Decor" || !assignNewOut.Box.IsFragile || len(assignNewOut.Box.Items) != 1 || assignNewOut.Box.Items[0].Quantity != 4 {
		t.Fatalf("unexpected newly created box: %+v", assignNewOut.Box)
	}
	if assignNewOut.Media.AIStatus != "done" || assignNewOut.Media.BoxID == nil || *assignNewOut.Media.BoxID != assignNewOut.Box.ID {
		t.Fatalf("expected media attached to newly created box, got %+v", assignNewOut.Media)
	}
	if gotCount := countBoxes(); gotCount != boxesBefore+1 {
		t.Fatalf("expected exactly +1 new box created, before=%d after=%d", boxesBefore, gotCount)
	}

	// 6. Unassigned audio upload explicitly mentioning existing box #911 -> auto-attaches cleanly without duplicates
	mockGeminiJSON = `{
		"detected_scope": "box",
		"box_number": 911,
		"caption": "Adding waffle maker to box 911",
		"transcript": "Adding the Belgian waffle maker to box 911.",
		"items": [
			{"name": "Belgian waffle maker", "quantity": 1, "color_details": "silver", "category": "appliances", "notes": ""}
		]
	}`
	recAutoMatch := uploadMultipart("/api/media/upload?sync=1", "box911-note.wav", "audio/wav", []byte("RIFF-mock-wav"), map[string]string{
		"scope": "inbox",
	})
	if recAutoMatch.Code != http.StatusCreated {
		t.Fatalf("auto-match upload failed: %d %s", recAutoMatch.Code, recAutoMatch.Body.String())
	}
	var autoMatchOut struct {
		Media MediaAsset `json:"media"`
	}
	_ = json.Unmarshal(recAutoMatch.Body.Bytes(), &autoMatchOut)
	createdMediaIDs = append(createdMediaIDs, autoMatchOut.Media.ID)
	if autoMatchOut.Media.AIStatus != "done" || autoMatchOut.Media.BoxID == nil || *autoMatchOut.Media.BoxID != box911.ID {
		t.Fatalf("expected auto-match to existing box #911, got status=%q box_id=%v", autoMatchOut.Media.AIStatus, autoMatchOut.Media.BoxID)
	}
	if gotCount := countBoxes(); gotCount != boxesBefore+1 {
		t.Fatalf("auto-match to existing box must not create duplicate box: got %d want %d", gotCount, boxesBefore+1)
	}
}

func jsonInt64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestPasskeysAndTOTPEndpoints(t *testing.T) {
	ssoSigner, err := auth.NewSSOSigner("https://hub.example.com", []byte(strings.Repeat("h", 32)))
	if err != nil {
		t.Fatal(err)
	}
	ssoJWKSMux := http.NewServeMux()
	ssoJWKSMux.HandleFunc("GET /.well-known/jwks.json", ssoSigner.HandleJWKS)
	ssoJWKSSrv := httptest.NewServer(ssoJWKSMux)
	defer ssoJWKSSrv.Close()

	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":                 "boxes",
			"APP_NAME":                 "Boxes",
			"APP_PUBLIC_ORIGIN":        "https://boxes.example.com",
			"APP_SESSION_KEY":          strings.Repeat("v", 32),
			"GOOGLE_CLIENT_ID":         "google-cid",
			"GOOGLE_CLIENT_SECRET":     "google-secret",
			"AUTH_ALLOWED_EMAILS":      "alice@example.com",
			"AUTH_ADMIN_EMAILS":        "alice@example.com",
			"AUTH_SSO_TRUSTED_ISSUERS": "https://hub.example.com",
			"AUTH_PASSKEY_ENABLED":     "true",
			"AUTH_TOTP_ENABLED":        "true",
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}

	authStore := auth.NewMemoryStore()
	authSvc := auth.NewService(cfg, authStore, nil)
	authSvc.SSOVerifier().SetIssuerJWKSURL("https://hub.example.com", ssoJWKSSrv.URL+"/.well-known/jwks.json")

	mux := http.NewServeMux()
	authSvc.RegisterRoutes(mux)
	handler := server.NewHandler(server.Options{Config: cfg, Mux: mux})

	// 1. /auth/config advertises passkey_enabled and totp_enabled.
	recCfg := httptest.NewRecorder()
	handler.ServeHTTP(recCfg, httptest.NewRequest(http.MethodGet, "https://boxes.example.com/auth/config", nil))
	if recCfg.Code != http.StatusOK {
		t.Fatalf("/auth/config failed: %d", recCfg.Code)
	}
	var cfgResp struct {
		PasskeyEnabled bool `json:"passkey_enabled"`
		TOTPEnabled    bool `json:"totp_enabled"`
	}
	if err := json.Unmarshal(recCfg.Body.Bytes(), &cfgResp); err != nil {
		t.Fatal(err)
	}
	if !cfgResp.PasskeyEnabled || !cfgResp.TOTPEnabled {
		t.Fatalf("expected passkey_enabled=true and totp_enabled=true, got %+v", cfgResp)
	}

	// 2. Discoverable passkey login begin works unauthenticated.
	reqBegin := httptest.NewRequest(http.MethodPost, "https://boxes.example.com/auth/passkey/login/begin", strings.NewReader(`{}`))
	reqBegin.Host = "boxes.example.com"
	reqBegin.Header.Set("Origin", "https://boxes.example.com")
	reqBegin.Header.Set("Content-Type", "application/json")
	recBegin := httptest.NewRecorder()
	handler.ServeHTTP(recBegin, reqBegin)
	if recBegin.Code != http.StatusOK || !strings.Contains(recBegin.Body.String(), "challenge_id") {
		t.Fatalf("POST /auth/passkey/login/begin failed: %d %s", recBegin.Code, recBegin.Body.String())
	}

	// 3. Authenticated user can begin TOTP enrollment and inspect /api/me/security.
	tok, err := ssoSigner.MintHandoffToken("https://boxes.example.com", "sub-alice", "alice@example.com", "Alice", 45*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	recHandoff := httptest.NewRecorder()
	handler.ServeHTTP(recHandoff, httptest.NewRequest(http.MethodGet, "https://boxes.example.com/auth/sso/handoff?token="+url.QueryEscape(tok), nil))
	var sessCookie *http.Cookie
	for _, c := range recHandoff.Result().Cookies() {
		if c.Name == "__Host-boxes_session" {
			sessCookie = c
		}
	}
	if sessCookie == nil {
		t.Fatal("missing session cookie")
	}

	reqTOTP := httptest.NewRequest(http.MethodPost, "https://boxes.example.com/api/me/totp/begin", strings.NewReader(`{}`))
	reqTOTP.Host = "boxes.example.com"
	reqTOTP.Header.Set("Origin", "https://boxes.example.com")
	reqTOTP.Header.Set("Content-Type", "application/json")
	reqTOTP.AddCookie(sessCookie)
	recTOTP := httptest.NewRecorder()
	handler.ServeHTTP(recTOTP, reqTOTP)
	if recTOTP.Code != http.StatusOK || !strings.Contains(recTOTP.Body.String(), "qr_svg") {
		t.Fatalf("POST /api/me/totp/begin failed: %d %s", recTOTP.Code, recTOTP.Body.String())
	}

	reqSec := httptest.NewRequest(http.MethodGet, "https://boxes.example.com/api/me/security", nil)
	reqSec.AddCookie(sessCookie)
	recSec := httptest.NewRecorder()
	handler.ServeHTTP(recSec, reqSec)
	if recSec.Code != http.StatusOK || !strings.Contains(recSec.Body.String(), `"passkey_available":true`) {
		t.Fatalf("GET /api/me/security failed: %d %s", recSec.Code, recSec.Body.String())
	}
}

func TestAnalyzerPkgAIAgyBridgeAndFallback(t *testing.T) {
	tmpDir := t.TempDir()
	samplePhoto := filepath.Join(tmpDir, "sample.jpg")
	if err := os.WriteFile(samplePhoto, []byte{0xff, 0xd8, 0xff, 0xd9}, 0o600); err != nil {
		t.Fatal(err)
	}

	var bridgeCalls int
	var gotAuth, gotApp, gotUser, gotThread, gotPath string
	var bridgeFail bool
	bridgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bridgeCalls++
		gotAuth = r.Header.Get("Authorization")
		gotApp = r.Header.Get("X-MWAP-App")
		gotUser = r.Header.Get("X-MWAP-User-ID")
		gotThread = r.Header.Get("X-MWAP-Thread-ID")
		gotPath = r.URL.Path
		if bridgeFail {
			http.Error(w, "bridge unavailable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{"content": map[string]any{"parts": []map[string]any{
					{"text": `{"box_number":42,"summary":"Via agy bridge","items":[{"name":"Camping lantern","quantity":1}]}`},
				}}},
			},
		})
	}))
	defer bridgeSrv.Close()

	var geminiCalls int
	var gotGeminiKey string
	geminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		geminiCalls++
		gotGeminiKey = r.Header.Get("x-goog-api-key")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{"content": map[string]any{"parts": []map[string]any{
					{"text": `{"box_number":99,"summary":"Via Gemini fallback","items":[{"name":"Fallback item","quantity":1}]}`},
				}}},
			},
		})
	}))
	defer geminiSrv.Close()

	// 1. AI_PROVIDER=agy with bridge configured and NO GEMINI_API_KEY reports AIEnabled() == true and routes to bridge.
	t.Setenv("AI_PROVIDER", "agy")
	t.Setenv("AI_BRIDGE_URL", bridgeSrv.URL)
	t.Setenv("AI_BRIDGE_TOKEN", "bridge-secret-token")
	t.Setenv("GEMINI_API_KEY", "")

	opts := Options{GeminiModel: "gemini-test"}
	if !opts.AIEnabled() {
		t.Fatal("expected Options.AIEnabled() == true when AI_PROVIDER=agy and bridge env is set")
	}

	cfg := &config.Config{
		AppSlug:       "boxes",
		AIProvider:    "agy",
		AIBridgeURL:   bridgeSrv.URL,
		AIBridgeToken: "bridge-secret-token",
	}
	svc := NewService(nil, cfg, opts, nil)
	defer svc.Close()
	if !svc.AIEnabled() {
		t.Fatal("expected Service.AIEnabled() == true when agy bridge is configured without GEMINI_API_KEY")
	}

	parsed, err := svc.Analyzer.callGemini(context.Background(), "user-42", "photo", samplePhoto, "image/jpeg", "inspect box", nil)
	if err != nil {
		t.Fatalf("callGemini via agy bridge failed: %v", err)
	}
	if bridgeCalls != 1 || geminiCalls != 0 {
		t.Fatalf("expected 1 bridge call and 0 gemini calls, got bridge=%d gemini=%d", bridgeCalls, geminiCalls)
	}
	if gotAuth != "Bearer bridge-secret-token" {
		t.Fatalf("expected Bearer bridge-secret-token, got %q", gotAuth)
	}
	if gotApp != "boxes" || gotUser != "user-42" || gotThread != "" {
		t.Fatalf("unexpected scope headers app=%q user=%q thread=%q", gotApp, gotUser, gotThread)
	}
	if gotPath != "/v1beta/models/gemini-test:generateContent" {
		t.Fatalf("unexpected bridge path %q", gotPath)
	}
	if gotSummary, _ := parsed["summary"].(string); gotSummary != "Via agy bridge" {
		t.Fatalf("expected summary from agy bridge, got %v", parsed)
	}

	// 2. When agy bridge returns 502 and GEMINI_API_KEY is set, callGemini falls back automatically to Gemini REST.
	bridgeFail = true
	svc.Opts.GeminiAPIKey = "fallback-gemini-key"
	svc.Analyzer.SetAPIBase(geminiSrv.URL)

	parsedFallback, err := svc.Analyzer.callGemini(context.Background(), "user-42", "photo", samplePhoto, "image/jpeg", "inspect box", nil)
	if err != nil {
		t.Fatalf("callGemini fallback failed: %v", err)
	}
	if bridgeCalls != 2 || geminiCalls != 1 {
		t.Fatalf("expected bridge=2 gemini=1 after fallback, got bridge=%d gemini=%d", bridgeCalls, geminiCalls)
	}
	if gotGeminiKey != "fallback-gemini-key" {
		t.Fatalf("expected x-goog-api-key fallback-gemini-key, got %q", gotGeminiKey)
	}
	if gotSummary, _ := parsedFallback["summary"].(string); gotSummary != "Via Gemini fallback" {
		t.Fatalf("expected summary from Gemini fallback, got %v", parsedFallback)
	}
}
