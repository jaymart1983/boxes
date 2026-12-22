package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
	"github.com/jaymart1983/modular-web-app-platform/pkg/config"
	"github.com/jaymart1983/modular-web-app-platform/pkg/db"
	"github.com/jaymart1983/modular-web-app-platform/pkg/mcp"
	"github.com/jaymart1983/modular-web-app-platform/pkg/server"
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
		ExtraCSRFExempt: []string{"/api/uploads/t/", "/api/auth/dev-login"},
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

	resRead := callMCP(`{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"ui://moving/box-card.html"}}`)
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
