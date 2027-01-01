package domain

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/ai"
)

const (
	geminiAPIBase          = "https://generativelanguage.googleapis.com"
	geminiInlineMaxBytes   = 14 * 1024 * 1024
	aiWorkerCount          = 2
	aiQueueCapacity        = 128
)

var (
	jsonFenceRe = regexp.MustCompile("(?s)```(?:json)?\\s*(.*?)\\s*```")
	placeholderDispositionLabels = map[string]bool{
		"donated item":        true,
		"donated items":       true,
		"donated item (photo)": true,
		"sold item":           true,
		"sold items":          true,
		"sold item (photo)":   true,
		"trashed / recycled":  true,
		"loose in storage":    true,
		"kept with us":        true,
		"loose item":          true,
		"trashed item":        true,
		"item":                true,
	}
)

type analyzeJob struct {
	mediaID    int64
	authUserID string
}

// Analyzer manages server-side Gemini multimodal video/photo/audio auto-cataloging.
type Analyzer struct {
	svc        *Service
	httpClient *http.Client
	apiBase    string
	queue      chan analyzeJob
	wg         sync.WaitGroup
	closeOnce  sync.Once
}

func NewAnalyzer(svc *Service) *Analyzer {
	a := &Analyzer{
		svc:        svc,
		httpClient: &http.Client{Timeout: 5 * time.Minute},
		apiBase:    geminiAPIBase,
		queue:      make(chan analyzeJob, aiQueueCapacity),
	}
	for i := 0; i < aiWorkerCount; i++ {
		a.wg.Add(1)
		go a.worker()
	}
	return a
}

// SetAPIBase overrides the Gemini API base URL (used in tests with httptest).
func (a *Analyzer) SetAPIBase(base string) {
	if strings.TrimSpace(base) != "" {
		a.apiBase = strings.TrimRight(strings.TrimSpace(base), "/")
	}
}

func (a *Analyzer) baseURL() string {
	if a.apiBase != "" {
		return a.apiBase
	}
	return geminiAPIBase
}

func (a *Analyzer) Close() {
	a.closeOnce.Do(func() {
		close(a.queue)
		a.wg.Wait()
	})
}

func (a *Analyzer) worker() {
	defer a.wg.Done()
	for job := range a.queue {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
		if _, err := a.AnalyzeMedia(ctx, job.mediaID, job.authUserID); err != nil {
			slog.Warn("background AI analysis failed", "media_id", job.mediaID, "err", err)
		}
		cancel()
	}
}

func (a *Analyzer) Enqueue(ctx context.Context, mediaID int64, authUserID string) bool {
	if !a.svc.AIEnabled() {
		return false
	}
	_, _ = a.svc.Pool.Exec(ctx, `
		UPDATE media_asset
		SET ai_status = 'queued', ai_summary = 'Queued for AI analysis...', ai_error = ''
		WHERE id = $1
	`, mediaID)
	select {
	case a.queue <- analyzeJob{mediaID: mediaID, authUserID: authUserID}:
		return true
	default:
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
			defer cancel()
			_, _ = a.AnalyzeMedia(bgCtx, mediaID, authUserID)
		}()
		return true
	}
}

func (a *Analyzer) setStage(ctx context.Context, mediaID int64, msg string) {
	if len(msg) > 400 {
		msg = msg[:400]
	}
	_, _ = a.svc.Pool.Exec(ctx, `
		UPDATE media_asset SET ai_status = 'processing', ai_summary = $1, ai_error = '' WHERE id = $2
	`, msg, mediaID)
}

func (a *Analyzer) AnalyzeMedia(ctx context.Context, mediaID int64, authUserID string) (*MediaAsset, error) {
	if !a.svc.AIEnabled() {
		return nil, errors.New("AI provider is not configured")
	}

	var mediaKind, scope, storageMode, mimeType, caption string
	var relPath, medPath *string
	var boxID, locID, dispID *int64
	err := a.svc.Pool.QueryRow(ctx, `
		SELECT media_kind, scope, storage_mode, rel_path, medium_path, mime_type, caption, box_id, location_id, disposition_id
		FROM media_asset WHERE id = $1
	`, mediaID).Scan(&mediaKind, &scope, &storageMode, &relPath, &medPath, &mimeType, &caption, &boxID, &locID, &dispID)
	if err != nil {
		return nil, err
	}

	fail := func(err error) (*MediaAsset, error) {
		msg := strings.TrimSpace(err.Error())
		if len(msg) > 400 {
			msg = msg[:400]
		}
		_, _ = a.svc.Pool.Exec(ctx, `
			UPDATE media_asset SET ai_status = 'error', ai_summary = '', ai_error = $1 WHERE id = $2
		`, msg, mediaID)
		return nil, err
	}

	if storageMode != "local" || relPath == nil || *relPath == "" {
		return fail(errors.New("media has no local file stored on disk"))
	}

	switch mediaKind {
	case "video":
		a.setStage(ctx, mediaID, "Preparing compact video proxy for AI...")
	case "audio":
		a.setStage(ctx, mediaID, "Preparing audio clip for AI...")
	default:
		a.setStage(ctx, mediaID, "Preparing photo for AI...")
	}

	payloadPath, payloadMIME, cleanupDir, err := a.preparePayload(ctx, mediaKind, relPath, medPath, mimeType)
	if cleanupDir != "" {
		defer os.RemoveAll(cleanupDir)
	}
	if err != nil {
		return fail(err)
	}

	var existingBoxLabel string
	if boxID != nil {
		var n *int
		var sc, title string
		if a.svc.Pool.QueryRow(ctx, `SELECT box_number, short_code, title FROM box WHERE id = $1`, *boxID).Scan(&n, &sc, &title) == nil {
			if n != nil {
				existingBoxLabel = fmt.Sprintf("Box #%d", *n)
			} else {
				existingBoxLabel = fmt.Sprintf("Box %s", sc)
			}
			if strings.TrimSpace(title) != "" {
				existingBoxLabel += " (" + strings.TrimSpace(title) + ")"
			}
		}
	}
	locMap, _ := a.svc.LocationPathMap(ctx)
	locNames := make([]string, 0, len(locMap))
	for _, p := range locMap {
		locNames = append(locNames, p)
	}

	prompt := buildGeminiPrompt(mediaKind, scope, existingBoxLabel, locNames, caption)
	parsed, err := a.callGemini(ctx, authUserID, mediaKind, payloadPath, payloadMIME, prompt, func(stage string) {
		a.setStage(ctx, mediaID, stage)
	})
	if err != nil {
		return fail(err)
	}

	a.setStage(ctx, mediaID, "Saving items, transcript & notes...")
	return a.ApplyAnalysis(ctx, mediaID, parsed, authUserID)
}

func (a *Analyzer) preparePayload(ctx context.Context, mediaKind string, relPath, medPath *string, mimeType string) (string, string, string, error) {
	if mediaKind == "photo" {
		if medPath != nil && *medPath != "" {
			if full, err := a.svc.Storage.ResolveRel(*medPath); err == nil {
				if _, err := os.Stat(full); err == nil {
					return full, "image/jpeg", "", nil
				}
			}
		}
		full, err := a.svc.Storage.ResolveRel(*relPath)
		if err != nil {
			return "", "", "", err
		}
		if mimeType == "" {
			mimeType = "image/jpeg"
		}
		return full, mimeType, "", nil
	}

	if mediaKind == "audio" {
		full, err := a.svc.Storage.ResolveRel(*relPath)
		if err != nil {
			return "", "", "", err
		}
		if _, err := os.Stat(full); err != nil {
			return "", "", "", err
		}
		cleanMIME, _ := NormalizeAudioMIME(mimeType, *relPath)
		return full, cleanMIME, "", nil
	}

	origFull, err := a.svc.Storage.ResolveRel(*relPath)
	if err != nil {
		return "", "", "", err
	}
	st, err := os.Stat(origFull)
	if err != nil {
		return "", "", "", err
	}
	ffmpegBin, _ := exec.LookPath("ffmpeg")
	if ffmpegBin != "" && st.Size() > 10*1024*1024 {
		tmpDir, err := os.MkdirTemp("", "boxes-ai-*")
		if err == nil {
			proxy := filepath.Join(tmpDir, "proxy.mp4")
			tctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			cmd := exec.CommandContext(
				tctx, ffmpegBin, "-y",
				"-i", origFull,
				"-vf", "scale='min(720,iw)':-2",
				"-r", "2",
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "30", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-ac", "1", "-b:a", "64k",
				"-movflags", "+faststart",
				proxy,
			)
			runErr := cmd.Run()
			cancel()
			if runErr == nil {
				if pst, err := os.Stat(proxy); err == nil && pst.Size() > 0 && pst.Size() < st.Size() {
					return proxy, "video/mp4", tmpDir, nil
				}
			}
			_ = os.RemoveAll(tmpDir)
		}
	}
	if mimeType == "" {
		mimeType = "video/mp4"
	}
	return origFull, mimeType, "", nil
}

func (a *Analyzer) callGemini(ctx context.Context, authUserID, mediaKind, filePath, mimeType, prompt string, onStage func(string)) (map[string]any, error) {
	st, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}
	aiCfg := a.svc.aiConfig()
	if base := strings.TrimRight(strings.TrimSpace(a.apiBase), "/"); base != "" && base != geminiAPIBase {
		if strings.HasSuffix(base, "/v1beta") {
			aiCfg.GeminiBaseURL = base
		} else {
			aiCfg.GeminiBaseURL = base + "/v1beta"
		}
	}
	apiKey := aiCfg.GeminiAPIKey
	model := a.svc.Opts.GeminiModel
	if model == "" {
		model = aiCfg.GeminiModel
	}
	if model == "" {
		model = "gemini-3.5-flash-lite"
	}

	var mediaPart map[string]any
	var uploadedFileName string
	useGeminiFilesAPI := false

	if st.Size() <= geminiInlineMaxBytes {
		if onStage != nil {
			onStage("Sending media to AI...")
		}
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return nil, err
		}
		mediaPart = map[string]any{
			"inlineData": map[string]any{
				"mimeType": mimeType,
				"data":     base64.StdEncoding.EncodeToString(raw),
			},
		}
	} else {
		if apiKey == "" {
			return nil, fmt.Errorf("media exceeds %d MB inline limit and GEMINI_API_KEY is not configured for Gemini Files API", geminiInlineMaxBytes/(1024*1024))
		}
		useGeminiFilesAPI = true
		if onStage != nil {
			onStage(fmt.Sprintf("Uploading %.1f MB media to Gemini Files API...", float64(st.Size())/(1024*1024)))
		}
		uri, name, err := a.uploadGeminiFile(ctx, apiKey, filePath, mimeType, st.Size())
		if err != nil {
			return nil, err
		}
		uploadedFileName = name
		defer a.deleteGeminiFile(apiKey, uploadedFileName)

		if onStage != nil {
			onStage("Waiting for Gemini to process uploaded media...")
		}
		if err := a.waitGeminiFileActive(ctx, apiKey, uploadedFileName); err != nil {
			return nil, err
		}
		mediaPart = map[string]any{
			"fileData": map[string]any{
				"mimeType": mimeType,
				"fileUri":  uri,
			},
		}
	}

	if onStage != nil {
		switch mediaKind {
		case "audio":
			onStage(fmt.Sprintf("AI (%s) listening & transcribing audio...", model))
		case "photo":
			onStage(fmt.Sprintf("AI (%s) inspecting photo...", model))
		default:
			onStage(fmt.Sprintf("AI (%s) watching & transcribing...", model))
		}
	}

	reqBody := map[string]any{
		"contents": []map[string]any{
			{
				"role": "user",
				"parts": []map[string]any{
					mediaPart,
					{"text": prompt},
				},
			},
		},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"temperature":      0.2,
		},
	}
	rawReq, _ := json.Marshal(reqBody)
	if useGeminiFilesAPI {
		// Gemini Files API URIs are bound to GEMINI_API_KEY and must execute against Gemini REST directly.
		aiCfg.Provider = ai.ProviderGemini
	}
	rawResp, err := ai.DoGeminiGenerateContent(ctx, ai.GeminiCallOptions{
		Config:     aiCfg,
		AppSlug:    aiCfg.AppSlug,
		UserID:     strings.TrimSpace(authUserID),
		ThreadID:   "",
		HTTPClient: a.httpClient,
	}, model, rawReq)
	if err != nil {
		return nil, fmt.Errorf("AI request failed: %w", err)
	}
	respBytes := rawResp.Body

	var genResp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &genResp); err != nil {
		return nil, fmt.Errorf("decode AI response: %w", err)
	}
	if len(genResp.Candidates) == 0 {
		return nil, errors.New("AI returned no candidates")
	}
	var textParts []string
	for _, p := range genResp.Candidates[0].Content.Parts {
		if !p.Thought && strings.TrimSpace(p.Text) != "" {
			textParts = append(textParts, p.Text)
		}
	}
	return parseGeminiJSON(strings.Join(textParts, "\n"))
}

func (a *Analyzer) uploadGeminiFile(ctx context.Context, apiKey, filePath, mimeType string, size int64) (string, string, error) {
	initURL := fmt.Sprintf("%s/upload/v1beta/files?key=%s", a.baseURL(), url.QueryEscape(apiKey))
	metaBody, _ := json.Marshal(map[string]any{"file": map[string]any{"display_name": filepath.Base(filePath)}})
	initReq, err := http.NewRequestWithContext(ctx, http.MethodPost, initURL, bytes.NewReader(metaBody))
	if err != nil {
		return "", "", err
	}
	initReq.Header.Set("X-Goog-Upload-Protocol", "resumable")
	initReq.Header.Set("X-Goog-Upload-Command", "start")
	initReq.Header.Set("X-Goog-Upload-Header-Content-Length", strconv.FormatInt(size, 10))
	initReq.Header.Set("X-Goog-Upload-Header-Content-Type", mimeType)
	initReq.Header.Set("Content-Type", "application/json")

	initResp, err := a.httpClient.Do(initReq)
	if err != nil {
		return "", "", err
	}
	defer initResp.Body.Close()
	if initResp.StatusCode >= 400 {
		b, _ := io.ReadAll(initResp.Body)
		return "", "", fmt.Errorf("gemini upload init HTTP %d: %s", initResp.StatusCode, truncateStr(string(b), 200))
	}
	uploadURL := initResp.Header.Get("X-Goog-Upload-URL")
	if uploadURL == "" {
		return "", "", errors.New("gemini did not return resumable upload URL")
	}

	f, err := os.Open(filePath)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, f)
	if err != nil {
		return "", "", err
	}
	upReq.ContentLength = size
	upReq.Header.Set("X-Goog-Upload-Offset", "0")
	upReq.Header.Set("X-Goog-Upload-Command", "upload, finalize")
	upReq.Header.Set("Content-Type", mimeType)

	upResp, err := a.httpClient.Do(upReq)
	if err != nil {
		return "", "", err
	}
	defer upResp.Body.Close()
	upBytes, _ := io.ReadAll(upResp.Body)
	if upResp.StatusCode >= 400 {
		return "", "", fmt.Errorf("gemini file upload HTTP %d: %s", upResp.StatusCode, truncateStr(string(upBytes), 200))
	}
	var parsed struct {
		File struct {
			Name string `json:"name"`
			URI  string `json:"uri"`
		} `json:"file"`
	}
	if err := json.Unmarshal(upBytes, &parsed); err != nil || parsed.File.URI == "" {
		return "", "", errors.New("gemini file upload returned invalid metadata")
	}
	return parsed.File.URI, parsed.File.Name, nil
}

func (a *Analyzer) waitGeminiFileActive(ctx context.Context, apiKey, fileName string) error {
	deadline := time.Now().Add(3 * time.Minute)
	statusURL := fmt.Sprintf("%s/v1beta/%s?key=%s", a.baseURL(), strings.TrimPrefix(fileName, "/"), url.QueryEscape(apiKey))
	for time.Now().Before(deadline) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, statusURL, nil)
		resp, err := a.httpClient.Do(req)
		if err != nil {
			return err
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var st struct {
			State string `json:"state"`
		}
		_ = json.Unmarshal(b, &st)
		switch strings.ToUpper(st.State) {
		case "ACTIVE", "":
			return nil
		case "FAILED":
			return errors.New("gemini video processing failed")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return errors.New("timed out waiting for Gemini video processing")
}

func (a *Analyzer) deleteGeminiFile(apiKey, fileName string) {
	if fileName == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	delURL := fmt.Sprintf("%s/v1beta/%s?key=%s", a.baseURL(), strings.TrimPrefix(fileName, "/"), url.QueryEscape(apiKey))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, delURL, nil)
	if err == nil {
		if resp, err := a.httpClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}
}

func parseGeminiJSON(raw string) (map[string]any, error) {
	text := strings.TrimSpace(raw)
	if m := jsonFenceRe.FindStringSubmatch(text); len(m) == 2 {
		text = strings.TrimSpace(m[1])
	}
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start >= 0 && end > start {
		text = text[start : end+1]
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil, fmt.Errorf("gemini returned non-JSON: %w", err)
	}
	return out, nil
}

func (a *Analyzer) ApplyAnalysis(ctx context.Context, mediaID int64, result map[string]any, authUserID string) (*MediaAsset, error) {
	var scope, curCap, curTrans, curVis string
	var boxID, locID, dispID *int64
	err := a.svc.Pool.QueryRow(ctx, `
		SELECT scope, box_id, location_id, disposition_id, caption, transcript, visual_notes
		FROM media_asset WHERE id = $1
	`, mediaID).Scan(&scope, &boxID, &locID, &dispID, &curCap, &curTrans, &curVis)
	if err != nil {
		return nil, err
	}

	newCap := strField(result, "caption")
	if newCap == "" {
		newCap = curCap
	}
	newTrans := strField(result, "transcript")
	if newTrans == "" {
		newTrans = curTrans
	}
	newVis := strField(result, "visual_notes")
	if newVis == "" {
		newVis = curVis
	}

	detectedScope := strings.ToLower(strField(result, "detected_scope"))
	detectedBoxNum := intField(result, "box_number")
	detectedShortCode := strings.ToUpper(strings.TrimSpace(strField(result, "box_short_code")))
	var summaryParts []string

	// Parse wall tags & items
	var wallTags []PhotoBoxTagInput
	if arr, ok := result["location_box_tags"].([]any); ok {
		for _, el := range arr {
			if m, ok := el.(map[string]any); ok {
				if bn := intField(m, "box_number"); bn != nil {
					wallTags = append(wallTags, PhotoBoxTagInput{
						BoxNumber:     bn,
						PositionHint:  strField(m, "position_hint"),
						DetectedLabel: strField(m, "detected_label"),
					})
				}
			}
		}
	}
	rawItems := make([]NewBoxItemInput, 0)
	if arr, ok := result["items"].([]any); ok {
		for _, el := range arr {
			if m, ok := el.(map[string]any); ok {
				name := strField(m, "name")
				if name == "" {
					continue
				}
				qty := 1
				if q := intField(m, "quantity"); q != nil && *q >= 1 {
					qty = *q
				}
				rawItems = append(rawItems, NewBoxItemInput{
					Name:         name,
					Quantity:     qty,
					ColorDetails: strField(m, "color_details"),
					Category:     strField(m, "category"),
					Notes:        strField(m, "notes"),
					Source:       "ai",
				})
			}
		}
	}

	aiTitle := truncateStr(strField(result, "box_title"), 200)
	aiRoom := truncateStr(strField(result, "category_room"), 100)
	aiLocName := truncateStr(strField(result, "location_name"), 150)
	aiPos := truncateStr(strField(result, "position_hint"), 200)
	aiNotes := truncateStr(strField(result, "notes"), 500)
	aiFragile := boolField(result, "is_fragile")
	aiPriority := boolField(result, "is_priority")

	finalAIStatus := "done"
	var pendingJSON *string

	attachToExistingBox := func(existingID int64, existingNum *int, existingCode string, existingLocID *int64) {
		boxID = &existingID
		scope = "box"
		resolvedLoc := existingLocID
		if resolvedLoc == nil && aiLocName != "" {
			if loc, err := a.svc.ResolveOrCreateLocation(ctx, aiLocName); err == nil {
				resolvedLoc = &loc.ID
			}
		}
		_, _ = a.svc.Pool.Exec(ctx, `
			UPDATE box
			SET title = CASE WHEN title = '' THEN $1 ELSE title END,
			    category_room = CASE WHEN category_room = '' THEN $2 ELSE category_room END,
			    location_id = COALESCE(location_id, $3),
			    position_hint = CASE WHEN position_hint = '' THEN $4 ELSE position_hint END,
			    is_fragile = is_fragile OR $5,
			    is_priority = is_priority OR $6,
			    status = CASE WHEN status = 'unassigned' THEN 'packing' ELSE status END,
			    updated_at = now()
			WHERE id = $7
		`, aiTitle, aiRoom, resolvedLoc, aiPos, aiFragile, aiPriority, existingID)

		var boxLabel string
		if existingNum != nil {
			boxLabel = "#" + strconv.Itoa(*existingNum)
		} else {
			boxLabel = existingCode
		}
		var added []BoxItem
		if len(rawItems) > 0 {
			added, _ = a.svc.AddItemsToBox(ctx, existingID, rawItems, "ai")
		}
		itemNote := "no new items"
		if len(added) > 0 {
			itemNote = fmt.Sprintf("%d new item(s)", len(added))
		}
		extra := ""
		if newTrans != "" {
			extra = " + transcript"
		}
		summaryParts = append(summaryParts, fmt.Sprintf("Cataloged Box %s (%s%s)", boxLabel, itemNote, extra))
	}

	// 0. Direct Add to Existing Box: when media was uploaded directly to a specific box_id,
	// bypass all box-guessing/creation and add extracted items directly to that exact box.
	if boxID != nil {
		var existingID int64
		var existingNum *int
		var existingCode string
		var existingLocID *int64
		if a.svc.Pool.QueryRow(ctx, `SELECT id, box_number, short_code, location_id FROM box WHERE id = $1`, *boxID).
			Scan(&existingID, &existingNum, &existingCode, &existingLocID) == nil {
			attachToExistingBox(existingID, existingNum, existingCode, existingLocID)
		} else {
			boxID = nil
		}
	}

	if boxID == nil {
		// 1. Disposition photo/video/audio
		dispMap, _ := result["disposition"].(map[string]any)
		dKind := strings.ToLower(strField(dispMap, "kind"))
		if dispID != nil || (scope == "inbox" && detectedScope == "disposition" && ValidDispositions[dKind]) {
			dName := strField(dispMap, "name")
			dColor := strField(dispMap, "color_details")
			dRecip := strField(dispMap, "recipient_or_buyer")
			dNotes := strField(dispMap, "notes")
			if dNotes == "" {
				dNotes = newCap
			}
			if dispID != nil {
				var curName, curDisp string
				if a.svc.Pool.QueryRow(ctx, `SELECT name, disposition FROM disposition_item WHERE id = $1`, *dispID).Scan(&curName, &curDisp) == nil {
					finalName := curName
					if placeholderDispositionLabels[strings.ToLower(strings.TrimSpace(curName))] && dName != "" {
						finalName = dName
					}
					_, _ = a.svc.Pool.Exec(ctx, `
						UPDATE disposition_item
						SET name = $1,
						    color_details = CASE WHEN color_details = '' THEN $2 ELSE color_details END,
						    recipient_or_buyer = CASE WHEN recipient_or_buyer = '' THEN $3 ELSE recipient_or_buyer END,
						    notes = CASE WHEN notes = '' THEN $4 ELSE notes END
						WHERE id = $5
					`, finalName, dColor, dRecip, dNotes, *dispID)
					summaryParts = append(summaryParts, fmt.Sprintf("Identified %s item: %s", curDisp, finalName))
				}
			} else {
				finalName := dName
				if finalName == "" {
					finalName = newCap
				}
				if finalName == "" {
					finalName = strings.ToUpper(dKind[:1]) + dKind[1:] + " item"
				}
				var createdID int64
				if err := a.svc.Pool.QueryRow(ctx, `
					INSERT INTO disposition_item (name, disposition, color_details, recipient_or_buyer, notes, source, auth_user_id)
					VALUES ($1, $2, $3, $4, $5, 'ai', $6::uuid) RETURNING id
				`, finalName, dKind, dColor, dRecip, dNotes, nullableUUID(authUserID)).Scan(&createdID); err == nil {
					dispID = &createdID
					scope = "disposition"
					summaryParts = append(summaryParts, fmt.Sprintf("Logged %s item: %s", dKind, finalName))
				}
			}
		} else if locID != nil || (scope == "inbox" && detectedScope == "location" && len(wallTags) > 0) {
			// 2. Storage-unit wall photo
			if locID == nil {
				if aiLocName != "" {
					if loc, err := a.svc.ResolveOrCreateLocation(ctx, aiLocName); err == nil {
						locID = &loc.ID
					}
				}
			}
			if locID != nil {
				scope = "location"
			}
			_, _ = a.svc.Pool.Exec(ctx, `
				UPDATE media_asset SET scope = $1, location_id = $2, caption = $3, transcript = $4, visual_notes = $5 WHERE id = $6
			`, scope, locID, newCap, newTrans, newVis, mediaID)
			if len(wallTags) > 0 {
				tagged, _ := a.svc.TagBoxesInLocationPhoto(ctx, mediaID, wallTags, true)
				nums := make([]string, 0, len(tagged))
				for _, t := range tagged {
					if t.BoxNumber != nil {
						nums = append(nums, fmt.Sprintf("#%d", *t.BoxNumber))
					}
				}
				summaryParts = append(summaryParts, fmt.Sprintf("Tagged %d box(es) in wall photo (%s)", len(tagged), strings.Join(nums, ", ")))
			} else {
				summaryParts = append(summaryParts, "Visually indexed storage overview photo")
			}
		} else {
			// 3. Check whether AI confidently matched an EXISTING box by box_number or short_code.
			var existingID int64
			var existingNum *int
			var existingCode string
			var existingLocID *int64
			matchedExisting := false

			if detectedBoxNum != nil {
				matchedExisting = a.svc.Pool.QueryRow(ctx, `SELECT id, box_number, short_code, location_id FROM box WHERE box_number = $1`, *detectedBoxNum).
					Scan(&existingID, &existingNum, &existingCode, &existingLocID) == nil
			}
			if !matchedExisting && detectedShortCode != "" {
				matchedExisting = a.svc.Pool.QueryRow(ctx, `SELECT id, box_number, short_code, location_id FROM box WHERE upper(short_code) = upper($1)`, detectedShortCode).
					Scan(&existingID, &existingNum, &existingCode, &existingLocID) == nil
			}

			if matchedExisting {
				attachToExistingBox(existingID, existingNum, existingCode, existingLocID)
			} else {
				// 4. Unknown box: do NOT auto-create a box! Persist media + extracted items & suggestions
				// as a Pending Import (`needs_box_assignment`) so the user can choose Existing Box vs New Box.
				finalAIStatus = "needs_box_assignment"
				suggestedTitle := aiTitle
				if suggestedTitle == "" {
					suggestedTitle = truncateStr(newCap, 120)
				}
				notesVal := aiNotes
				if notesVal == "" && newCap != "" && newCap != suggestedTitle {
					notesVal = newCap
				}
				pending := PendingBoxImport{
					SuggestedBoxNumber: detectedBoxNum,
					SuggestedShortCode: detectedShortCode,
					SuggestedTitle:     suggestedTitle,
					CategoryRoom:       aiRoom,
					LocationName:       aiLocName,
					PositionHint:       aiPos,
					IsFragile:          aiFragile,
					IsPriority:         aiPriority,
					Notes:              notesVal,
					Items:              rawItems,
				}
				if b, err := json.Marshal(pending); err == nil {
					s := string(b)
					pendingJSON = &s
				}
				if len(rawItems) > 0 {
					summaryParts = append(summaryParts, fmt.Sprintf("Extracted %d item(s) — choose an existing box or create a new box", len(rawItems)))
				} else if newTrans != "" {
					summaryParts = append(summaryParts, "Transcribed — choose an existing box or create a new box")
				} else {
					summaryParts = append(summaryParts, "Analyzed — choose an existing box or create a new box")
				}
			}
		}
	}

	aiSummary := truncateStr(strings.Join(summaryParts, "; "), 400)
	_, err = a.svc.Pool.Exec(ctx, `
		UPDATE media_asset
		SET scope = $1, box_id = $2, location_id = $3, disposition_id = $4,
		    caption = $5, transcript = $6, visual_notes = $7,
		    ai_status = $8, ai_pending_payload = $9::jsonb, ai_summary = $10, ai_error = '', ai_analyzed_at = now()
		WHERE id = $11
	`, scope, boxID, locID, dispID, newCap, newTrans, newVis, finalAIStatus, pendingJSON, aiSummary, mediaID)
	if err != nil {
		return nil, err
	}
	return a.svc.GetMediaByID(ctx, mediaID)
}

func buildGeminiPrompt(mediaKind, currentScope, existingBoxLabel string, existingLocs []string, existingCaption string) string {
	locHint := "(none saved yet)"
	if len(existingLocs) > 0 {
		maxL := len(existingLocs)
		if maxL > 25 {
			maxL = 25
		}
		locHint = strings.Join(existingLocs[:maxL], ", ")
	}
	boxHint := "unknown (read or listen for an explicit box number or 6-character tag code; leave null if none is clearly stated or shown)"
	if existingBoxLabel != "" {
		boxHint = fmt.Sprintf("%s — DIRECT ATTACH (do NOT create or switch boxes; focus on extracting every item, quantity, color, and note for this box)", existingBoxLabel)
	}
	capHint := strings.TrimSpace(existingCaption)
	if capHint == "" {
		capHint = "(none)"
	}
	action := "inspect this photo"
	switch mediaKind {
	case "video":
		action = "watch the ENTIRE video AND listen closely to ALL spoken narration"
	case "audio":
		action = "listen closely to the ENTIRE spoken audio recording"
	}

	return fmt.Sprintf(`You are the AI inventory cataloger for a family's Boxes app.
Carefully %s.

Context:
- Media type: %s
- Current media scope: %s
- Currently linked box: %s
- User note/caption: %s
- Known storage locations: %s

Instructions:
1. Determine what this media represents:
   - "box": Inside or outside of a moving box (single box photo, narrated box walkthrough video, or spoken audio inventory list of items in a box).
   - "location": Storage unit / garage wall overview photo showing multiple stacked boxes with visible giant numbers.
   - "disposition": Pile or item being donated, sold, trashed, or kept loose.
2. For a "box":
   - Read any giant handwritten or printed box number OR listen for the speaker explicitly saying a box number (e.g. "This is box 14"). Put the integer in box_number (or null if none is clearly mentioned/visible — NEVER guess a box number).
   - If a 6-character alphanumeric box tag code is visible or spoken, put it in box_short_code (or "" if none).
   - Extract EVERY item mentioned aloud OR visible in the box into items (include quantity, color_details/material, category, and notes).
   - Suggest a concise box_title (e.g. "Kitchen Cookware & Small Appliances"), category_room (e.g. "Kitchen"), and location_name if mentioned.
   - Set is_fragile=true if glass, ceramics, breakables, or fragile labels are mentioned/visible.
   - Set is_priority=true if the speaker mentions needing the box soon or opening it first.
3. For a "location":
   - List EVERY visible giant box number in location_box_tags with a short spatial position_hint (e.g. "bottom-left, under Box 12").
4. For a "disposition":
   - Fill disposition with kind (donated|sold|trashed|loose|with_us), a concise descriptive name of the item(s), color_details, and any mentioned recipient_or_buyer.
5. ALWAYS fill:
   - transcript: verbatim speech transcript from video or audio recordings (empty string "" for silent videos or photos).
   - visual_notes: rich description of ALL visible objects, colors, fabrics, labels, and background items for photos/videos (empty string "" for audio-only clips).
   - notes: any extra spoken reminders or packing notes not captured by individual items.
   - caption: short 1-sentence human summary.

Return ONLY valid JSON matching this exact schema:
{
  "detected_scope": "box" | "location" | "disposition" | "inbox",
  "box_number": integer or null,
  "box_short_code": string,
  "box_title": string,
  "category_room": string,
  "location_name": string,
  "position_hint": string,
  "is_fragile": boolean,
  "is_priority": boolean,
  "notes": string,
  "caption": string,
  "transcript": string,
  "visual_notes": string,
  "items": [
    {"name": string, "quantity": integer, "color_details": string, "category": string, "notes": string}
  ],
  "location_box_tags": [
    {"box_number": integer, "position_hint": string, "detected_label": string}
  ],
  "disposition": {
    "kind": "donated" | "sold" | "trashed" | "loose" | "with_us" | "",
    "name": string,
    "color_details": string,
    "recipient_or_buyer": string,
    "notes": string
  }
}`, action, mediaKind, currentScope, boxHint, capHint, locHint)
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func boolField(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

func intField(m map[string]any, key string) *int {
	if m == nil {
		return nil
	}
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	switch n := v.(type) {
	case float64:
		if n >= 1 {
			i := int(n)
			return &i
		}
	case int:
		if n >= 1 {
			return &n
		}
	case string:
		cleaned := strings.TrimLeft(strings.TrimSpace(n), "#")
		if i, err := strconv.Atoi(cleaned); err == nil && i >= 1 {
			return &i
		}
	}
	return nil
}

func nonEmptyPtr(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
