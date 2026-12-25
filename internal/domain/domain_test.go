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
