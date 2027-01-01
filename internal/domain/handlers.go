package domain

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/security"
)

const (
	maxChunkBytes      = 24 << 20
	maxChunksPerUpload = 256
)

// RegisterRoutes mounts all Boxes domain HTTP API routes onto mux.
func (s *Service) RegisterRoutes(mux *http.ServeMux, authSvc *auth.Service) {
	reqAuth := func(h http.HandlerFunc) http.Handler {
		return authSvc.RequireAuth(h)
	}

	// App runtime capabilities (auth/sessions live on mwap /api/me & /auth/*).
	mux.HandleFunc("GET /api/capabilities", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{
			"google_enabled":    authSvc.GoogleEnabled(),
			"dev_login_enabled": s.Cfg.DevLogin,
			"ai_enabled":        s.AIEnabled(),
			"ai_auto_analyze":   s.Opts.AIAutoAnalyze,
			"ai_model":          s.Opts.GeminiModel,
			"public_origin":     s.Cfg.PublicOrigin,
			"app_name":          s.Cfg.AppName,
			"app_slug":          s.Cfg.AppSlug,
		})
	})

	// Boxes & items
	mux.Handle("GET /api/boxes", reqAuth(s.handleListBoxes))
	mux.Handle("POST /api/boxes", reqAuth(s.handleCreateBox))
	mux.Handle("POST /api/boxes/tags/batch", reqAuth(s.handleCreateTagBatch))
	mux.Handle("GET /api/boxes/{ref}", reqAuth(s.handleGetBox))
	mux.Handle("PATCH /api/boxes/{ref}", reqAuth(s.handleUpdateBox))
	mux.Handle("DELETE /api/boxes/{ref}", reqAuth(s.handleDeleteBox))
	mux.Handle("POST /api/boxes/{ref}/items", reqAuth(s.handleAddBoxItem))
	mux.Handle("PATCH /api/boxes/{ref}/items/{item_id}", reqAuth(s.handleUpdateBoxItem))
	mux.Handle("DELETE /api/boxes/{ref}/items/{item_id}", reqAuth(s.handleDeleteBoxItem))

	// Storage locations & facility search
	mux.Handle("GET /api/locations/place-search", reqAuth(s.handlePlaceSearch))
	mux.Handle("GET /api/locations", reqAuth(s.handleListLocations))
	mux.Handle("POST /api/locations", reqAuth(s.handleCreateLocation))
	mux.Handle("GET /api/locations/{location_id}", reqAuth(s.handleGetLocation))
	mux.Handle("PATCH /api/locations/{location_id}", reqAuth(s.handleUpdateLocation))
	mux.Handle("DELETE /api/locations/{location_id}", reqAuth(s.handleDeleteLocation))
	mux.Handle("POST /api/locations/photos/{media_id}/tags", reqAuth(s.handleTagLocationPhoto))

	// Dispositions
	mux.Handle("GET /api/dispositions", reqAuth(s.handleListDispositions))
	mux.Handle("POST /api/dispositions/snap", reqAuth(s.handleSnapDisposition))
	mux.Handle("POST /api/dispositions", reqAuth(s.handleCreateDisposition))
	mux.Handle("PATCH /api/dispositions/{disposition_id}", reqAuth(s.handleUpdateDisposition))
	mux.Handle("DELETE /api/dispositions/{disposition_id}", reqAuth(s.handleDeleteDisposition))

	// Search
	mux.Handle("GET /api/search", reqAuth(s.handleSearch))

	// Media, chunked resumable uploads, AI analysis progress & binary streaming
	mux.Handle("GET /api/media", reqAuth(s.handleListMedia))
	mux.Handle("GET /api/media/progress", reqAuth(s.handleMediaProgress))
	mux.Handle("GET /api/media/pending-box", reqAuth(s.handleListPendingBoxImports))
	mux.Handle("POST /api/media/analyze-pending", reqAuth(s.handleAnalyzePending))
	mux.Handle("POST /api/media/upload", reqAuth(s.handleUploadMedia))
	mux.Handle("POST /api/media/chunks/init", reqAuth(s.handleChunkInit))
	mux.Handle("PUT /api/media/chunks/{upload_id}/{chunk_index}", reqAuth(s.handleChunkPut))
	mux.Handle("POST /api/media/chunks/{upload_id}/complete", reqAuth(s.handleChunkComplete))
	mux.Handle("DELETE /api/media/chunks/{upload_id}", reqAuth(s.handleChunkCancel))
	mux.Handle("GET /api/media/{media_id}", reqAuth(s.handleGetMedia))
	mux.Handle("POST /api/media/{media_id}/analyze", reqAuth(s.handleAnalyzeMedia))
	mux.Handle("POST /api/media/{media_id}/assign-box", reqAuth(s.handleAssignMediaBox))
	mux.Handle("POST /api/media/{media_id}/dismiss-pending", reqAuth(s.handleDismissPendingBox))
	mux.Handle("PATCH /api/media/{media_id}", reqAuth(s.handleUpdateMedia))
	mux.Handle("DELETE /api/media/{media_id}", reqAuth(s.handleDeleteMedia))
	mux.Handle("GET /api/media/{media_id}/file", reqAuth(s.handleServeMedia("rel_path")))
	mux.Handle("GET /api/media/{media_id}/medium", reqAuth(s.handleServeMedia("medium_path")))
	mux.Handle("GET /api/media/{media_id}/thumb", reqAuth(s.handleServeMedia("thumb_path")))
	mux.Handle("GET /api/media/{media_id}/keyframes/{keyframe_id}", reqAuth(s.handleServeKeyframe("rel_path")))
	mux.Handle("GET /api/media/{media_id}/keyframes/{keyframe_id}/thumb", reqAuth(s.handleServeKeyframe("thumb_path")))

	// Single-use pre-signed upload tickets minted via MCP (CSRF-exempt in server.Options)
	mux.HandleFunc("PUT /api/uploads/t/{token}", s.handleUploadViaTicketPut)
	mux.HandleFunc("POST /api/uploads/t/{token}", s.handleUploadViaTicketPost)
}

// --- Boxes Handlers ---

func (s *Service) handleListBoxes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	statusFilter := strings.TrimSpace(q.Get("status"))
	categoryRoom := strings.TrimSpace(q.Get("category_room"))
	includeUnassigned := q.Get("include_unassigned") == "true" || q.Get("include_unassigned") == "1"
	limit := parseQueryInt(q.Get("limit"), 100)
	locID := parseQueryInt64Ptr(q.Get("location_id"))

	boxes, err := s.ListBoxes(r.Context(), statusFilter, locID, categoryRoom, includeUnassigned, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"boxes": boxes})
}

func (s *Service) handleCreateBox(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	var body struct {
		BoxNumber    *int   `json:"box_number"`
		ShortCode    string `json:"short_code"`
		Title        string `json:"title"`
		CategoryRoom string `json:"category_room"`
		Status       string `json:"status"`
		IsFragile    bool   `json:"is_fragile"`
		IsPriority   bool   `json:"is_priority"`
		LocationID   *int64 `json:"location_id"`
		LocationName string `json:"location_name"`
		PositionHint string `json:"position_hint"`
		Notes        string `json:"notes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload.")
		return
	}
	if body.BoxNumber != nil {
		var exists int
		if s.Pool.QueryRow(r.Context(), `SELECT 1 FROM box WHERE box_number = $1`, *body.BoxNumber).Scan(&exists) == nil {
			writeErr(w, http.StatusConflict, fmt.Sprintf("Box #%d already exists.", *body.BoxNumber))
			return
		}
	}
	if body.Status == "" {
		body.Status = "packing"
	}
	id, err := s.UpsertBox(r.Context(), UpsertBoxInput{
		BoxNumber:    body.BoxNumber,
		ShortCode:    body.ShortCode,
		Title:        &body.Title,
		CategoryRoom: &body.CategoryRoom,
		Status:       &body.Status,
		IsFragile:    &body.IsFragile,
		IsPriority:   &body.IsPriority,
		LocationID:   body.LocationID,
		LocationName: body.LocationName,
		PositionHint: &body.PositionHint,
		Notes:        &body.Notes,
		AuthUserID:   u.ID,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	detail, err := s.GetBoxDetail(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, detail)
}

func (s *Service) handleCreateTagBatch(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	var body struct {
		Count         int  `json:"count"`
		AssignNumbers bool `json:"assign_numbers"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload.")
		return
	}
	if body.Count < 1 {
		body.Count = 12
	}
	if body.Count > 60 {
		body.Count = 60
	}
	var startNum int
	if body.AssignNumbers {
		var err error
		startNum, err = s.NextBoxNumber(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	created := make([]TagBatchItem, 0, body.Count)
	for i := 0; i < body.Count; i++ {
		code, err := s.UniqueShortCode(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		var num *int
		st := "unassigned"
		if body.AssignNumbers {
			n := startNum + i
			num = &n
			st = "packing"
		}
		var item TagBatchItem
		if err := s.Pool.QueryRow(r.Context(), `
			INSERT INTO box (box_number, short_code, status, auth_user_id)
			VALUES ($1, $2, $3, $4::uuid)
			RETURNING id, box_number, short_code, status
		`, num, code, st, nullableUUID(u.ID)).Scan(&item.ID, &item.BoxNumber, &item.ShortCode, &item.Status); err == nil {
			created = append(created, item)
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"tags": created})
}

func (s *Service) handleGetBox(w http.ResponseWriter, r *http.Request) {
	boxID, err := s.ResolveBoxID(r.Context(), r.PathValue("ref"))
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Box or tag not found.")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	detail, err := s.GetBoxDetail(r.Context(), boxID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Service) handleUpdateBox(w http.ResponseWriter, r *http.Request) {
	boxID, err := s.ResolveBoxID(r.Context(), r.PathValue("ref"))
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Box not found.")
		return
	}
	var body struct {
		BoxNumber     *int    `json:"box_number"`
		Title         *string `json:"title"`
		CategoryRoom  *string `json:"category_room"`
		Status        *string `json:"status"`
		IsFragile     *bool   `json:"is_fragile"`
		IsPriority    *bool   `json:"is_priority"`
		LocationID    *int64  `json:"location_id"`
		ClearLocation bool    `json:"clear_location"`
		PositionHint  *string `json:"position_hint"`
		Notes         *string `json:"notes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload.")
		return
	}
	if body.Status != nil && !ValidBoxStatuses[*body.Status] {
		writeErr(w, http.StatusBadRequest, "Invalid box status.")
		return
	}

	var curNum *int
	var curTitle, curRoom, curStatus, curPos, curNotes string
	var curFragile, curPriority bool
	var curLoc *int64
	if err := s.Pool.QueryRow(r.Context(), `
		SELECT box_number, title, category_room, status, is_fragile, is_priority, location_id, position_hint, notes
		FROM box WHERE id = $1
	`, boxID).Scan(&curNum, &curTitle, &curRoom, &curStatus, &curFragile, &curPriority, &curLoc, &curPos, &curNotes); err != nil {
		writeErr(w, http.StatusNotFound, "Box not found.")
		return
	}

	if body.BoxNumber != nil && (curNum == nil || *body.BoxNumber != *curNum) {
		var conflictID int64
		if s.Pool.QueryRow(r.Context(), `SELECT id FROM box WHERE box_number = $1`, *body.BoxNumber).Scan(&conflictID) == nil && conflictID != boxID {
			writeErr(w, http.StatusConflict, fmt.Sprintf("Box #%d already exists.", *body.BoxNumber))
			return
		}
		curNum = body.BoxNumber
	}
	if body.Title != nil {
		curTitle = strings.TrimSpace(*body.Title)
	}
	if body.CategoryRoom != nil {
		curRoom = strings.TrimSpace(*body.CategoryRoom)
	}
	if body.Status != nil {
		curStatus = *body.Status
	}
	if curNum != nil && curStatus == "unassigned" {
		curStatus = "packing"
	}
	if body.IsFragile != nil {
		curFragile = *body.IsFragile
	}
	if body.IsPriority != nil {
		curPriority = *body.IsPriority
	}
	if body.ClearLocation {
		curLoc = nil
	} else if body.LocationID != nil {
		curLoc = body.LocationID
	}
	if body.PositionHint != nil {
		curPos = strings.TrimSpace(*body.PositionHint)
	}
	if body.Notes != nil {
		curNotes = strings.TrimSpace(*body.Notes)
	}

	if _, err := s.Pool.Exec(r.Context(), `
		UPDATE box
		SET box_number = $1, title = $2, category_room = $3, status = $4,
		    is_fragile = $5, is_priority = $6, location_id = $7, position_hint = $8, notes = $9, updated_at = now()
		WHERE id = $10
	`, curNum, curTitle, curRoom, curStatus, curFragile, curPriority, curLoc, curPos, curNotes, boxID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	detail, err := s.GetBoxDetail(r.Context(), boxID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Service) handleDeleteBox(w http.ResponseWriter, r *http.Request) {
	boxID, err := s.ResolveBoxID(r.Context(), r.PathValue("ref"))
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Box not found.")
		return
	}
	_, err = s.Pool.Exec(r.Context(), `DELETE FROM box WHERE id = $1`, boxID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": boxID})
}

func (s *Service) handleAddBoxItem(w http.ResponseWriter, r *http.Request) {
	boxID, err := s.ResolveBoxID(r.Context(), r.PathValue("ref"))
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Box not found.")
		return
	}
	var body NewBoxItemInput
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeErr(w, http.StatusBadRequest, "Item name is required.")
		return
	}
	if body.Source == "" {
		body.Source = "manual"
	}
	created, err := s.AddItemsToBox(r.Context(), boxID, []NewBoxItemInput{body}, "manual")
	if err != nil || len(created) == 0 {
		writeErr(w, http.StatusBadRequest, "Could not add item.")
		return
	}
	writeJSON(w, http.StatusCreated, created[0])
}

func (s *Service) handleUpdateBoxItem(w http.ResponseWriter, r *http.Request) {
	boxID, err := s.ResolveBoxID(r.Context(), r.PathValue("ref"))
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Box not found.")
		return
	}
	itemID, err := strconv.ParseInt(r.PathValue("item_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid item id.")
		return
	}
	var cur BoxItem
	if err := s.Pool.QueryRow(r.Context(), `
		SELECT id, name, quantity, color_details, category, notes, source, confidence
		FROM box_item WHERE id = $1 AND box_id = $2
	`, itemID, boxID).Scan(&cur.ID, &cur.Name, &cur.Quantity, &cur.ColorDetails, &cur.Category, &cur.Notes, &cur.Source, &cur.Confidence); err != nil {
		writeErr(w, http.StatusNotFound, "Item not found.")
		return
	}
	var body struct {
		Name         *string `json:"name"`
		Quantity     *int    `json:"quantity"`
		ColorDetails *string `json:"color_details"`
		Category     *string `json:"category"`
		Notes        *string `json:"notes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload.")
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		cur.Name = strings.TrimSpace(*body.Name)
	}
	if body.Quantity != nil && *body.Quantity >= 1 {
		cur.Quantity = *body.Quantity
	}
	if body.ColorDetails != nil {
		cur.ColorDetails = strings.TrimSpace(*body.ColorDetails)
	}
	if body.Category != nil {
		cur.Category = strings.TrimSpace(*body.Category)
	}
	if body.Notes != nil {
		cur.Notes = strings.TrimSpace(*body.Notes)
	}
	_, err = s.Pool.Exec(r.Context(), `
		UPDATE box_item SET name = $1, quantity = $2, color_details = $3, category = $4, notes = $5, updated_at = now()
		WHERE id = $6 AND box_id = $7
	`, cur.Name, cur.Quantity, cur.ColorDetails, cur.Category, cur.Notes, itemID, boxID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, _ = s.Pool.Exec(r.Context(), `UPDATE box SET updated_at = now() WHERE id = $1`, boxID)
	writeJSON(w, http.StatusOK, cur)
}

func (s *Service) handleDeleteBoxItem(w http.ResponseWriter, r *http.Request) {
	boxID, err := s.ResolveBoxID(r.Context(), r.PathValue("ref"))
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Box not found.")
		return
	}
	itemID, err := strconv.ParseInt(r.PathValue("item_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid item id.")
		return
	}
	_, err = s.Pool.Exec(r.Context(), `DELETE FROM box_item WHERE id = $1 AND box_id = $2`, itemID, boxID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": itemID})
}

// --- Locations Handlers ---

func (s *Service) handlePlaceSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 {
		writeErr(w, http.StatusBadRequest, "Query must be at least 2 characters.")
		return
	}
	lat := parseQueryFloatPtr(r.URL.Query().Get("lat"))
	lon := parseQueryFloatPtr(r.URL.Query().Get("lon"))
	limit := parseQueryInt(r.URL.Query().Get("limit"), 8)
	matches, err := SearchNearbyPlaces(r.Context(), q, lat, lon, limit, s.Opts.GooglePlacesAPIKey)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Place lookup failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": q, "results": matches})
}

func (s *Service) handleListLocations(w http.ResponseWriter, r *http.Request) {
	locs, err := s.ListLocations(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"locations": locs})
}

func (s *Service) handleCreateLocation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string   `json:"name"`
		ParentID    *int64   `json:"parent_id"`
		Description string   `json:"description"`
		SortOrder   int      `json:"sort_order"`
		Address     string   `json:"address"`
		Phone       string   `json:"phone"`
		UnitNumber  string   `json:"unit_number"`
		GateCode    string   `json:"gate_code"`
		Hours       string   `json:"hours"`
		Website     string   `json:"website"`
		Latitude    *float64 `json:"latitude"`
		Longitude   *float64 `json:"longitude"`
		PlaceID     string   `json:"place_id"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeErr(w, http.StatusBadRequest, "Location name is required.")
		return
	}
	var loc StorageLocation
	err := s.Pool.QueryRow(r.Context(), `
		INSERT INTO storage_location (
			name, parent_id, description, sort_order,
			address, phone, unit_number, gate_code, hours, website, latitude, longitude, place_id
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING id, name, parent_id, description, sort_order, address, phone, unit_number, gate_code, hours, website, latitude, longitude, place_id
	`,
		strings.TrimSpace(body.Name), body.ParentID, strings.TrimSpace(body.Description), body.SortOrder,
		strings.TrimSpace(body.Address), strings.TrimSpace(body.Phone), strings.TrimSpace(body.UnitNumber),
		strings.TrimSpace(body.GateCode), strings.TrimSpace(body.Hours), strings.TrimSpace(body.Website),
		body.Latitude, body.Longitude, strings.TrimSpace(body.PlaceID),
	).Scan(&loc.ID, &loc.Name, &loc.ParentID, &loc.Description, &loc.SortOrder, &loc.Address, &loc.Phone, &loc.UnitNumber, &loc.GateCode, &loc.Hours, &loc.Website, &loc.Latitude, &loc.Longitude, &loc.PlaceID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	paths, _ := s.LocationPathMap(r.Context())
	loc.Path = paths[loc.ID]
	if loc.Path == "" {
		loc.Path = loc.Name
	}
	writeJSON(w, http.StatusCreated, loc)
}

func (s *Service) handleGetLocation(w http.ResponseWriter, r *http.Request) {
	locID, err := strconv.ParseInt(r.PathValue("location_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid location id.")
		return
	}
	det, err := s.GetLocationDetail(r.Context(), locID)
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Location not found.")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, det)
}

func (s *Service) handleUpdateLocation(w http.ResponseWriter, r *http.Request) {
	locID, err := strconv.ParseInt(r.PathValue("location_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid location id.")
		return
	}
	var cur StorageLocation
	err = s.Pool.QueryRow(r.Context(), `
		SELECT id, name, parent_id, description, sort_order, address, phone, unit_number, gate_code, hours, website, latitude, longitude, place_id
		FROM storage_location WHERE id = $1
	`, locID).Scan(&cur.ID, &cur.Name, &cur.ParentID, &cur.Description, &cur.SortOrder, &cur.Address, &cur.Phone, &cur.UnitNumber, &cur.GateCode, &cur.Hours, &cur.Website, &cur.Latitude, &cur.Longitude, &cur.PlaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "Location not found.")
		return
	}
	var body struct {
		Name        *string  `json:"name"`
		ParentID    *int64   `json:"parent_id"`
		ClearParent bool     `json:"clear_parent"`
		Description *string  `json:"description"`
		SortOrder   *int     `json:"sort_order"`
		Address     *string  `json:"address"`
		Phone       *string  `json:"phone"`
		UnitNumber  *string  `json:"unit_number"`
		GateCode    *string  `json:"gate_code"`
		Hours       *string  `json:"hours"`
		Website     *string  `json:"website"`
		Latitude    *float64 `json:"latitude"`
		Longitude   *float64 `json:"longitude"`
		ClearCoords bool     `json:"clear_coords"`
		PlaceID     *string  `json:"place_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload.")
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		cur.Name = strings.TrimSpace(*body.Name)
	}
	if body.ClearParent {
		cur.ParentID = nil
	} else if body.ParentID != nil {
		if *body.ParentID == locID {
			writeErr(w, http.StatusBadRequest, "Location cannot be its own parent.")
			return
		}
		cur.ParentID = body.ParentID
	}
	if body.Description != nil {
		cur.Description = strings.TrimSpace(*body.Description)
	}
	if body.SortOrder != nil {
		cur.SortOrder = *body.SortOrder
	}
	if body.Address != nil {
		cur.Address = strings.TrimSpace(*body.Address)
	}
	if body.Phone != nil {
		cur.Phone = strings.TrimSpace(*body.Phone)
	}
	if body.UnitNumber != nil {
		cur.UnitNumber = strings.TrimSpace(*body.UnitNumber)
	}
	if body.GateCode != nil {
		cur.GateCode = strings.TrimSpace(*body.GateCode)
	}
	if body.Hours != nil {
		cur.Hours = strings.TrimSpace(*body.Hours)
	}
	if body.Website != nil {
		cur.Website = strings.TrimSpace(*body.Website)
	}
	if body.ClearCoords {
		cur.Latitude = nil
		cur.Longitude = nil
	} else {
		if body.Latitude != nil {
			cur.Latitude = body.Latitude
		}
		if body.Longitude != nil {
			cur.Longitude = body.Longitude
		}
	}
	if body.PlaceID != nil {
		cur.PlaceID = strings.TrimSpace(*body.PlaceID)
	}

	_, err = s.Pool.Exec(r.Context(), `
		UPDATE storage_location
		SET name=$1, parent_id=$2, description=$3, sort_order=$4,
		    address=$5, phone=$6, unit_number=$7, gate_code=$8, hours=$9, website=$10,
		    latitude=$11, longitude=$12, place_id=$13, updated_at=now()
		WHERE id=$14
	`, cur.Name, cur.ParentID, cur.Description, cur.SortOrder, cur.Address, cur.Phone, cur.UnitNumber, cur.GateCode, cur.Hours, cur.Website, cur.Latitude, cur.Longitude, cur.PlaceID, locID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	paths, _ := s.LocationPathMap(r.Context())
	cur.Path = paths[cur.ID]
	writeJSON(w, http.StatusOK, cur)
}

func (s *Service) handleDeleteLocation(w http.ResponseWriter, r *http.Request) {
	locID, err := strconv.ParseInt(r.PathValue("location_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid location id.")
		return
	}
	if err := s.DeleteLocation(r.Context(), locID); errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Location not found.")
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": locID})
}

func (s *Service) handleTagLocationPhoto(w http.ResponseWriter, r *http.Request) {
	mediaID, err := strconv.ParseInt(r.PathValue("media_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid media id.")
		return
	}
	var body struct {
		Tags              []PhotoBoxTagInput `json:"tags"`
		UpdateBoxLocation *bool              `json:"update_box_location"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload.")
		return
	}
	upd := true
	if body.UpdateBoxLocation != nil {
		upd = *body.UpdateBoxLocation
	}
	tags, err := s.TagBoxesInLocationPhoto(r.Context(), mediaID, body.Tags, upd)
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Media photo not found.")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

// --- Dispositions Handlers ---

func (s *Service) handleListDispositions(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.URL.Query().Get("disposition"))
	limit := parseQueryInt(r.URL.Query().Get("limit"), 100)
	list, err := s.ListDispositions(r.Context(), kind, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dispositions": list})
}

func (s *Service) handleSnapDisposition(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid multipart upload.")
		return
	}
	disp := strings.TrimSpace(r.FormValue("disposition"))
	if disp == "" {
		disp = "donated"
	}
	if !ValidDispositions[disp] {
		writeErr(w, http.StatusBadRequest, "Invalid disposition type.")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Missing file upload.")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, s.Opts.MaxUploadBytes+1))
	if err != nil || len(raw) == 0 {
		writeErr(w, http.StatusBadRequest, "Empty upload.")
		return
	}
	if int64(len(raw)) > s.Opts.MaxUploadBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "Uploaded file exceeds max allowed size.")
		return
	}
	label := strings.TrimSpace(r.FormValue("name"))
	if label == "" {
		label = DispositionDefaultLabels[disp]
	}
	notes := strings.TrimSpace(r.FormValue("notes"))
	var dispID int64
	var occ time.Time
	err = s.Pool.QueryRow(r.Context(), `
		INSERT INTO disposition_item (name, disposition, notes, source, auth_user_id)
		VALUES ($1, $2, $3, 'manual', $4::uuid)
		RETURNING id, occurred_at
	`, label, disp, notes, nullableUUID(u.ID)).Scan(&dispID, &occ)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	fname := header.Filename
	if fname == "" {
		fname = "snap.jpg"
	}
	ctype := strings.ToLower(header.Header.Get("Content-Type"))
	kind := detectMediaKind(ctype, fname)
	capText := notes
	if capText == "" {
		capText = label
	}
	saved, err := s.StoreLocalMediaBytes(r.Context(), raw, StoreMediaInput{
		Filename:      fname,
		MIMEType:      ctype,
		MediaKind:     kind,
		Scope:         "disposition",
		DispositionID: &dispID,
		Caption:       capText,
		AuthUserID:    u.ID,
	})
	if err != nil {
		_, _ = s.Pool.Exec(r.Context(), `DELETE FROM disposition_item WHERE id = $1`, dispID)
		writeErr(w, http.StatusBadRequest, "Could not process uploaded media: "+err.Error())
		return
	}
	if s.AIEnabled() && s.Opts.AIAutoAnalyze && s.Analyzer.Enqueue(r.Context(), saved.ID, u.ID) {
		saved.AIStatus = "queued"
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"disposition": DispositionItem{
			ID:          dispID,
			Name:        label,
			Disposition: disp,
			Notes:       notes,
			OccurredAt:  formatTime(occ),
			ThumbURL:    saved.ThumbURL,
			Media:       []MediaAsset{*saved},
		},
	})
}

func (s *Service) handleCreateDisposition(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	var body struct {
		Name             string `json:"name"`
		Disposition      string `json:"disposition"`
		LocationID       *int64 `json:"location_id"`
		LocationName     string `json:"location_name"`
		ColorDetails     string `json:"color_details"`
		RecipientOrBuyer string `json:"recipient_or_buyer"`
		PriceCents       *int   `json:"price_cents"`
		Notes            string `json:"notes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload.")
		return
	}
	if body.Disposition == "" {
		body.Disposition = "donated"
	}
	if !ValidDispositions[body.Disposition] {
		writeErr(w, http.StatusBadRequest, "Invalid disposition type.")
		return
	}
	locID := body.LocationID
	if locID == nil && strings.TrimSpace(body.LocationName) != "" {
		if loc, err := s.ResolveOrCreateLocation(r.Context(), body.LocationName); err == nil {
			locID = &loc.ID
		}
	}
	label := strings.TrimSpace(body.Name)
	if label == "" {
		label = DispositionDefaultLabels[body.Disposition]
	}
	var out DispositionItem
	var occ time.Time
	err := s.Pool.QueryRow(r.Context(), `
		INSERT INTO disposition_item (
			name, disposition, location_id, color_details, recipient_or_buyer, price_cents, notes, source, auth_user_id
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'manual', $8::uuid)
		RETURNING id, name, disposition, location_id, color_details, recipient_or_buyer, price_cents, notes, occurred_at
	`, label, body.Disposition, locID, strings.TrimSpace(body.ColorDetails), strings.TrimSpace(body.RecipientOrBuyer), body.PriceCents, strings.TrimSpace(body.Notes), nullableUUID(u.ID)).
		Scan(&out.ID, &out.Name, &out.Disposition, &out.LocationID, &out.ColorDetails, &out.RecipientOrBuyer, &out.PriceCents, &out.Notes, &occ)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out.OccurredAt = formatTime(occ)
	out.Media = []MediaAsset{}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Service) handleUpdateDisposition(w http.ResponseWriter, r *http.Request) {
	dispID, err := strconv.ParseInt(r.PathValue("disposition_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid disposition id.")
		return
	}
	var cur DispositionItem
	var occ time.Time
	err = s.Pool.QueryRow(r.Context(), `
		SELECT id, name, disposition, location_id, color_details, recipient_or_buyer, price_cents, notes, occurred_at
		FROM disposition_item WHERE id = $1
	`, dispID).Scan(&cur.ID, &cur.Name, &cur.Disposition, &cur.LocationID, &cur.ColorDetails, &cur.RecipientOrBuyer, &cur.PriceCents, &cur.Notes, &occ)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "Disposition item not found.")
		return
	}
	var body struct {
		Name             *string `json:"name"`
		Disposition      *string `json:"disposition"`
		LocationID       *int64  `json:"location_id"`
		ClearLocation    bool    `json:"clear_location"`
		ColorDetails     *string `json:"color_details"`
		RecipientOrBuyer *string `json:"recipient_or_buyer"`
		PriceCents       *int    `json:"price_cents"`
		Notes            *string `json:"notes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload.")
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		cur.Name = strings.TrimSpace(*body.Name)
	}
	if body.Disposition != nil {
		if !ValidDispositions[*body.Disposition] {
			writeErr(w, http.StatusBadRequest, "Invalid disposition type.")
			return
		}
		cur.Disposition = *body.Disposition
	}
	if body.ClearLocation {
		cur.LocationID = nil
	} else if body.LocationID != nil {
		cur.LocationID = body.LocationID
	}
	if body.ColorDetails != nil {
		cur.ColorDetails = strings.TrimSpace(*body.ColorDetails)
	}
	if body.RecipientOrBuyer != nil {
		cur.RecipientOrBuyer = strings.TrimSpace(*body.RecipientOrBuyer)
	}
	if body.PriceCents != nil {
		cur.PriceCents = body.PriceCents
	}
	if body.Notes != nil {
		cur.Notes = strings.TrimSpace(*body.Notes)
	}
	_, err = s.Pool.Exec(r.Context(), `
		UPDATE disposition_item
		SET name=$1, disposition=$2, location_id=$3, color_details=$4, recipient_or_buyer=$5, price_cents=$6, notes=$7, updated_at=now()
		WHERE id=$8
	`, cur.Name, cur.Disposition, cur.LocationID, cur.ColorDetails, cur.RecipientOrBuyer, cur.PriceCents, cur.Notes, dispID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cur.OccurredAt = formatTime(occ)
	writeJSON(w, http.StatusOK, cur)
}

func (s *Service) handleDeleteDisposition(w http.ResponseWriter, r *http.Request) {
	dispID, err := strconv.ParseInt(r.PathValue("disposition_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid disposition id.")
		return
	}
	_, err = s.Pool.Exec(r.Context(), `DELETE FROM disposition_item WHERE id = $1`, dispID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": dispID})
}

// --- Search Handler ---

func (s *Service) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := parseQueryInt(r.URL.Query().Get("limit"), 20)
	res, err := s.SearchInventory(r.Context(), q, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Media, Chunked Uploads & AI Progress Handlers ---

func (s *Service) handleListMedia(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	scope := strings.TrimSpace(q.Get("scope"))
	limit := parseQueryInt(q.Get("limit"), 50)
	var boxID *int64
	if ref := strings.TrimSpace(q.Get("box_ref")); ref != "" {
		if id, err := s.ResolveBoxID(r.Context(), ref); err == nil {
			boxID = &id
		} else {
			writeJSON(w, http.StatusOK, map[string]any{"media": []MediaAsset{}})
			return
		}
	}
	locID := parseQueryInt64Ptr(q.Get("location_id"))
	dispID := parseQueryInt64Ptr(q.Get("disposition_id"))

	list, err := s.ListMediaForScope(r.Context(), scope, boxID, locID, dispID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"media": list})
}

func (s *Service) handleGetMedia(w http.ResponseWriter, r *http.Request) {
	mediaID, err := strconv.ParseInt(r.PathValue("media_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid media id.")
		return
	}
	m, err := s.GetMediaByID(r.Context(), mediaID)
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Media not found.")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"media": m})
}

func (s *Service) handleListPendingBoxImports(w http.ResponseWriter, r *http.Request) {
	limit := parseQueryInt(r.URL.Query().Get("limit"), 50)
	items, err := s.ListPendingBoxImports(r.Context(), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": len(items), "items": items})
}

func (s *Service) handleAssignMediaBox(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	mediaID, err := strconv.ParseInt(r.PathValue("media_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid media id.")
		return
	}
	var rawBody struct {
		Mode         string             `json:"mode"`
		BoxID        *int64             `json:"box_id"`
		BoxRef       string             `json:"box_ref"`
		BoxNumber    *int               `json:"box_number"`
		Title        string             `json:"title"`
		CategoryRoom string             `json:"category_room"`
		Status       string             `json:"status"`
		LocationID   *int64             `json:"location_id"`
		LocationName string             `json:"location_name"`
		PositionHint string             `json:"position_hint"`
		Notes        string             `json:"notes"`
		IsFragile    bool               `json:"is_fragile"`
		IsPriority   bool               `json:"is_priority"`
		Items        *[]NewBoxItemInput `json:"items"`
	}
	if err := decodeJSON(r, &rawBody); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload.")
		return
	}
	in := AssignMediaBoxInput{
		Mode:         rawBody.Mode,
		BoxID:        rawBody.BoxID,
		BoxRef:       rawBody.BoxRef,
		BoxNumber:    rawBody.BoxNumber,
		Title:        rawBody.Title,
		CategoryRoom: rawBody.CategoryRoom,
		Status:       rawBody.Status,
		LocationID:   rawBody.LocationID,
		LocationName: rawBody.LocationName,
		PositionHint: rawBody.PositionHint,
		Notes:        rawBody.Notes,
		IsFragile:    rawBody.IsFragile,
		IsPriority:   rawBody.IsPriority,
		AuthUserID:   u.ID,
	}
	if rawBody.Items != nil {
		in.Items = *rawBody.Items
		in.ItemsSet = true
	}

	media, boxDetail, added, err := s.AssignMediaToBox(r.Context(), mediaID, in)
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Media or target box not found.")
		return
	}
	if errors.Is(err, ErrConflict) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if errors.Is(err, ErrBadInput) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"media":       media,
		"box":         boxDetail,
		"added_items": added,
	})
}

func (s *Service) handleDismissPendingBox(w http.ResponseWriter, r *http.Request) {
	mediaID, err := strconv.ParseInt(r.PathValue("media_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid media id.")
		return
	}
	m, err := s.DismissPendingBoxImport(r.Context(), mediaID)
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Media not found.")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"media": m})
}

func (s *Service) handleMediaProgress(w http.ResponseWriter, r *http.Request) {
	limit := parseQueryInt(r.URL.Query().Get("limit"), 60)
	statusFilter := strings.TrimSpace(r.URL.Query().Get("ai_status"))

	counts := map[string]int{"queued": 0, "processing": 0, "needs_box_assignment": 0, "done": 0, "error": 0, "none": 0}
	totalCount := 0
	cRows, err := s.Pool.Query(r.Context(), `SELECT ai_status, count(*) FROM media_asset GROUP BY ai_status`)
	if err == nil {
		for cRows.Next() {
			var st string
			var cnt int
			if cRows.Scan(&st, &cnt) == nil {
				counts[st] = cnt
				totalCount += cnt
			}
		}
		cRows.Close()
	}

	var rows pgx.Rows
	if statusFilter != "" && statusFilter != "all" {
		if statusFilter == "active" {
			rows, err = s.Pool.Query(r.Context(), `
				SELECT `+mediaSelectCols+` FROM media_asset
				WHERE ai_status IN ('queued', 'processing')
				ORDER BY CASE ai_status WHEN 'processing' THEN 0 ELSE 1 END, created_at DESC LIMIT $1
			`, limit)
		} else {
			rows, err = s.Pool.Query(r.Context(), `
				SELECT `+mediaSelectCols+` FROM media_asset
				WHERE ai_status = $1 ORDER BY created_at DESC, id DESC LIMIT $2
			`, statusFilter, limit)
		}
	} else {
		rows, err = s.Pool.Query(r.Context(), `
			SELECT `+mediaSelectCols+` FROM media_asset
			ORDER BY CASE ai_status
				WHEN 'processing' THEN 0
				WHEN 'queued' THEN 1
				WHEN 'needs_box_assignment' THEN 2
				WHEN 'error' THEN 3
				WHEN 'none' THEN 4
				ELSE 5
			END, created_at DESC, id DESC
			LIMIT $1
		`, limit)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	items := make([]MediaAsset, 0)
	for rows.Next() {
		if m, err := s.scanMediaRow(rows); err == nil {
			items = append(items, m)
		}
	}
	rows.Close()
	for i := range items {
		s.attachKeyframes(r.Context(), &items[i])
		s.attachBoxRef(r.Context(), &items[i])
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ai_enabled":      s.AIEnabled(),
		"ai_auto_analyze": s.Opts.AIAutoAnalyze,
		"ai_model":        s.Opts.GeminiModel,
		"counts": map[string]int{
			"active":               counts["queued"] + counts["processing"],
			"queued":               counts["queued"],
			"processing":           counts["processing"],
			"needs_box_assignment": counts["needs_box_assignment"],
			"done":                 counts["done"],
			"error":                counts["error"],
			"none":                 counts["none"],
			"pending":              counts["none"],
			"total":                totalCount,
		},
		"items": items,
	})
}

func (s *Service) handleAnalyzePending(w http.ResponseWriter, r *http.Request) {
	if !s.AIEnabled() {
		writeErr(w, http.StatusServiceUnavailable, "AI provider is not configured (set AI_PROVIDER=agy with AI_BRIDGE_URL/AI_BRIDGE_TOKEN, or GEMINI_API_KEY).")
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	rows, err := s.Pool.Query(r.Context(), `
		SELECT id FROM media_asset
		WHERE storage_mode = 'local' AND ai_status IN ('none', 'error')
		ORDER BY created_at DESC LIMIT 50
	`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	queued := 0
	for _, id := range ids {
		if s.Analyzer.Enqueue(r.Context(), id, u.ID) {
			queued++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"queued": queued, "queued_count": queued, "media_ids": ids})
}

func (s *Service) handleUploadMedia(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid multipart upload.")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Missing file upload.")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, s.Opts.MaxUploadBytes+1))
	if err != nil || len(raw) == 0 {
		writeErr(w, http.StatusBadRequest, "Empty upload.")
		return
	}
	if int64(len(raw)) > s.Opts.MaxUploadBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "Uploaded file exceeds max allowed size.")
		return
	}
	scope := strings.TrimSpace(r.FormValue("scope"))
	if scope == "" {
		scope = "inbox"
	}
	var boxID *int64
	if rawBoxID := parseQueryInt64Ptr(r.FormValue("box_id")); rawBoxID != nil {
		var verifiedID int64
		if err := s.Pool.QueryRow(r.Context(), `SELECT id FROM box WHERE id = $1`, *rawBoxID).Scan(&verifiedID); err != nil {
			writeErr(w, http.StatusNotFound, "Target box not found.")
			return
		}
		boxID = &verifiedID
		scope = "box"
	} else if ref := strings.TrimSpace(r.FormValue("box_ref")); ref != "" {
		id, err := s.ResolveBoxID(r.Context(), ref)
		if err != nil {
			writeErr(w, http.StatusNotFound, "Target box not found.")
			return
		}
		boxID = &id
		if scope == "inbox" {
			scope = "box"
		}
	}
	locID := parseQueryInt64Ptr(r.FormValue("location_id"))
	dispID := parseQueryInt64Ptr(r.FormValue("disposition_id"))
	fname := header.Filename
	if fname == "" {
		fname = "upload.jpg"
	}
	ctype := strings.ToLower(header.Header.Get("Content-Type"))
	kind := detectMediaKind(ctype, fname)
	saved, err := s.StoreLocalMediaBytes(r.Context(), raw, StoreMediaInput{
		Filename:      fname,
		MIMEType:      ctype,
		MediaKind:     kind,
		Scope:         scope,
		BoxID:         boxID,
		LocationID:    locID,
		DispositionID: dispID,
		Caption:       r.FormValue("caption"),
		Transcript:    r.FormValue("transcript"),
		VisualNotes:   r.FormValue("visual_notes"),
		AuthUserID:    u.ID,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Could not process uploaded media: "+err.Error())
		return
	}
	autoRaw := strings.ToLower(strings.TrimSpace(r.FormValue("auto_analyze")))
	autoWanted := autoRaw != "false" && autoRaw != "0" && autoRaw != "no"
	syncRaw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sync")))
	if syncRaw == "" {
		syncRaw = strings.ToLower(strings.TrimSpace(r.FormValue("sync")))
	}
	syncWanted := syncRaw == "true" || syncRaw == "1"
	if autoWanted && s.AIEnabled() && s.Opts.AIAutoAnalyze {
		if syncWanted {
			if analyzed, err := s.Analyzer.AnalyzeMedia(r.Context(), saved.ID, u.ID); err == nil && analyzed != nil {
				saved = analyzed
			}
		} else if s.Analyzer.Enqueue(r.Context(), saved.ID, u.ID) {
			saved.AIStatus = "queued"
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"media": saved})
}

type chunkSessionMeta struct {
	UploadID      string `json:"upload_id"`
	UserID        string `json:"user_id"`
	Filename      string `json:"filename"`
	MIMEType      string `json:"mime_type"`
	TotalSize     int64  `json:"total_size"`
	ChunkSize     int64  `json:"chunk_size"`
	TotalChunks   int    `json:"total_chunks"`
	Scope         string `json:"scope"`
	BoxID         *int64 `json:"box_id"`
	LocationID    *int64 `json:"location_id"`
	Disposition   string `json:"disposition"`
	DispositionID *int64 `json:"disposition_id"`
	Caption       string `json:"caption"`
	Transcript    string `json:"transcript"`
	VisualNotes   string `json:"visual_notes"`
	AutoAnalyze   bool   `json:"auto_analyze"`
}

func (s *Service) loadChunkMeta(uploadID, userID string) (string, *chunkSessionMeta, error) {
	dir, err := s.Storage.ChunkSessionDir(uploadID)
	if err != nil {
		return "", nil, ErrNotFound
	}
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return "", nil, ErrNotFound
	}
	var meta chunkSessionMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return "", nil, ErrNotFound
	}
	if meta.UserID != userID {
		return "", nil, errors.New("forbidden")
	}
	return dir, &meta, nil
}

func (s *Service) handleChunkInit(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	var body struct {
		Filename      string `json:"filename"`
		MIMEType      string `json:"mime_type"`
		TotalSize     int64  `json:"total_size"`
		ChunkSize     int64  `json:"chunk_size"`
		Scope         string `json:"scope"`
		BoxID         *int64 `json:"box_id"`
		BoxRef        string `json:"box_ref"`
		LocationID    *int64 `json:"location_id"`
		Disposition   string `json:"disposition"`
		DispositionID *int64 `json:"disposition_id"`
		Caption       string `json:"caption"`
		Transcript    string `json:"transcript"`
		VisualNotes   string `json:"visual_notes"`
		AutoAnalyze   *bool  `json:"auto_analyze"`
	}
	if err := decodeJSON(r, &body); err != nil || body.TotalSize < 1 {
		writeErr(w, http.StatusBadRequest, "Invalid chunk upload init payload.")
		return
	}
	if body.TotalSize > s.Opts.MaxUploadBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("File exceeds max allowed size (%d MB).", s.Opts.MaxUploadBytes/(1024*1024)))
		return
	}
	if body.ChunkSize <= 0 {
		body.ChunkSize = 16 << 20
	}
	if body.ChunkSize > maxChunkBytes {
		body.ChunkSize = maxChunkBytes
	}
	scope := strings.TrimSpace(body.Scope)
	if scope == "" {
		scope = "inbox"
	}
	if body.Disposition != "" {
		if !ValidDispositions[body.Disposition] {
			writeErr(w, http.StatusBadRequest, "Invalid disposition type.")
			return
		}
		scope = "disposition"
	}
	if !ValidScopes[scope] {
		writeErr(w, http.StatusBadRequest, "Invalid media scope.")
		return
	}
	var boxID *int64
	if body.BoxID != nil {
		var verifiedID int64
		if err := s.Pool.QueryRow(r.Context(), `SELECT id FROM box WHERE id = $1`, *body.BoxID).Scan(&verifiedID); err != nil {
			writeErr(w, http.StatusNotFound, "Target box not found.")
			return
		}
		boxID = &verifiedID
		scope = "box"
	} else if strings.TrimSpace(body.BoxRef) != "" {
		id, err := s.ResolveBoxID(r.Context(), body.BoxRef)
		if err != nil {
			writeErr(w, http.StatusNotFound, "Target box not found.")
			return
		}
		boxID = &id
		if scope == "inbox" {
			scope = "box"
		}
	}
	totalChunks := int(math.Ceil(float64(body.TotalSize) / float64(body.ChunkSize)))
	if totalChunks < 1 || totalChunks > maxChunksPerUpload {
		writeErr(w, http.StatusBadRequest, "Invalid chunk count for file size.")
		return
	}
	_ = s.Storage.EnsureDirs()
	s.Storage.CleanupStaleChunks(24 * time.Hour)

	var rb [16]byte
	_, _ = rand.Read(rb[:])
	uploadID := hex.EncodeToString(rb[:])
	dir, err := s.Storage.ChunkSessionDir(uploadID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	auto := true
	if body.AutoAnalyze != nil {
		auto = *body.AutoAnalyze
	}
	fname := strings.TrimSpace(body.Filename)
	if fname == "" {
		fname = "upload.mp4"
	}
	meta := chunkSessionMeta{
		UploadID:      uploadID,
		UserID:        u.ID,
		Filename:      fname,
		MIMEType:      strings.ToLower(strings.TrimSpace(body.MIMEType)),
		TotalSize:     body.TotalSize,
		ChunkSize:     body.ChunkSize,
		TotalChunks:   totalChunks,
		Scope:         scope,
		BoxID:         boxID,
		LocationID:    body.LocationID,
		Disposition:   body.Disposition,
		DispositionID: body.DispositionID,
		Caption:       body.Caption,
		Transcript:    body.Transcript,
		VisualNotes:   body.VisualNotes,
		AutoAnalyze:   auto,
	}
	rawMeta, _ := json.Marshal(meta)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), rawMeta, 0o640); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"upload_id":    uploadID,
		"chunk_size":   body.ChunkSize,
		"total_chunks": totalChunks,
	})
}

func (s *Service) handleChunkPut(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	uploadID := r.PathValue("upload_id")
	idx, err := strconv.Atoi(r.PathValue("chunk_index"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid chunk index.")
		return
	}
	dir, meta, err := s.loadChunkMeta(uploadID, u.ID)
	if err != nil {
		if err.Error() == "forbidden" {
			writeErr(w, http.StatusForbidden, "Upload session belongs to another user.")
			return
		}
		writeErr(w, http.StatusNotFound, "Upload session not found.")
		return
	}
	if idx < 0 || idx >= meta.TotalChunks {
		writeErr(w, http.StatusBadRequest, "Chunk index out of range.")
		return
	}
	limit := meta.ChunkSize
	if limit > maxChunkBytes {
		limit = maxChunkBytes
	}
	tmpPath := filepath.Join(dir, fmt.Sprintf("part-%06d.tmp", idx))
	partPath := filepath.Join(dir, fmt.Sprintf("part-%06d", idx))
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	n, copyErr := io.Copy(f, io.LimitReader(r.Body, limit+1))
	_ = f.Close()
	if copyErr != nil || n == 0 {
		_ = os.Remove(tmpPath)
		writeErr(w, http.StatusBadRequest, "Empty or unreadable chunk.")
		return
	}
	if n > limit {
		_ = os.Remove(tmpPath)
		writeErr(w, http.StatusRequestEntityTooLarge, "Chunk exceeds declared chunk_size.")
		return
	}
	if err := os.Rename(tmpPath, partPath); err != nil {
		_ = os.Remove(tmpPath)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "chunk_index": idx, "received_bytes": n})
}

func (s *Service) handleChunkComplete(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	uploadID := r.PathValue("upload_id")
	dir, meta, err := s.loadChunkMeta(uploadID, u.ID)
	if err != nil {
		if err.Error() == "forbidden" {
			writeErr(w, http.StatusForbidden, "Upload session belongs to another user.")
			return
		}
		writeErr(w, http.StatusNotFound, "Upload session not found.")
		return
	}
	defer os.RemoveAll(dir)

	var missing []int
	partPaths := make([]string, meta.TotalChunks)
	for i := 0; i < meta.TotalChunks; i++ {
		p := filepath.Join(dir, fmt.Sprintf("part-%06d", i))
		partPaths[i] = p
		if _, err := os.Stat(p); err != nil {
			missing = append(missing, i)
		}
	}
	if len(missing) > 0 {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Missing chunk(s): %v", missing))
		return
	}

	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(meta.Filename)), ".")
	if ext == "" || len(ext) > 8 || !isAlnum(ext) {
		ext = "mp4"
	}
	assembled := filepath.Join(dir, "assembled."+ext)
	outFile, err := os.OpenFile(assembled, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var written int64
	for _, p := range partPaths {
		inF, err := os.Open(p)
		if err != nil {
			_ = outFile.Close()
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		n, err := io.Copy(outFile, inF)
		_ = inF.Close()
		_ = os.Remove(p)
		if err != nil {
			_ = outFile.Close()
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		written += n
	}
	_ = outFile.Close()

	if written != meta.TotalSize {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Assembled size mismatch (%d != %d).", written, meta.TotalSize))
		return
	}

	kind := detectMediaKind(meta.MIMEType, meta.Filename)
	scope := meta.Scope
	dispID := meta.DispositionID
	caption := meta.Caption
	var createdDisp *DispositionItem
	if meta.Disposition != "" && dispID == nil {
		label := DispositionDefaultLabels[meta.Disposition]
		if label == "" {
			label = meta.Disposition
		}
		var id int64
		var occ time.Time
		if err := s.Pool.QueryRow(r.Context(), `
			INSERT INTO disposition_item (name, disposition, notes, source, auth_user_id)
			VALUES ($1, $2, $3, 'manual', $4::uuid) RETURNING id, occurred_at
		`, label, meta.Disposition, strings.TrimSpace(caption), nullableUUID(u.ID)).Scan(&id, &occ); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		dispID = &id
		scope = "disposition"
		if strings.TrimSpace(caption) == "" {
			caption = label
		}
		createdDisp = &DispositionItem{
			ID:          id,
			Name:        label,
			Disposition: meta.Disposition,
			Notes:       strings.TrimSpace(meta.Caption),
			OccurredAt:  formatTime(occ),
		}
	}

	saved, err := s.StoreLocalMediaFromPath(r.Context(), assembled, StoreMediaInput{
		Filename:      meta.Filename,
		MIMEType:      meta.MIMEType,
		MediaKind:     kind,
		Scope:         scope,
		BoxID:         meta.BoxID,
		LocationID:    meta.LocationID,
		DispositionID: dispID,
		Caption:       caption,
		Transcript:    meta.Transcript,
		VisualNotes:   meta.VisualNotes,
		AuthUserID:    u.ID,
	})
	if err != nil {
		if createdDisp != nil {
			_, _ = s.Pool.Exec(r.Context(), `DELETE FROM disposition_item WHERE id = $1`, createdDisp.ID)
		}
		writeErr(w, http.StatusBadRequest, "Could not process uploaded media: "+err.Error())
		return
	}
	if meta.AutoAnalyze && s.AIEnabled() && s.Opts.AIAutoAnalyze && s.Analyzer.Enqueue(r.Context(), saved.ID, u.ID) {
		saved.AIStatus = "queued"
	}
	if createdDisp != nil {
		createdDisp.ThumbURL = saved.ThumbURL
		createdDisp.Media = []MediaAsset{*saved}
		writeJSON(w, http.StatusCreated, map[string]any{"media": saved, "disposition": createdDisp})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"media": saved})
}

func (s *Service) handleChunkCancel(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	dir, _, err := s.loadChunkMeta(r.PathValue("upload_id"), u.ID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "Upload session not found.")
		return
	}
	_ = os.RemoveAll(dir)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleAnalyzeMedia(w http.ResponseWriter, r *http.Request) {
	if !s.AIEnabled() {
		writeErr(w, http.StatusServiceUnavailable, "AI provider is not configured (set AI_PROVIDER=agy with AI_BRIDGE_URL/AI_BRIDGE_TOKEN, or GEMINI_API_KEY).")
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	mediaID, err := strconv.ParseInt(r.PathValue("media_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid media id.")
		return
	}
	if r.URL.Query().Get("sync") == "true" || r.URL.Query().Get("sync") == "1" {
		m, err := s.Analyzer.AnalyzeMedia(r.Context(), mediaID, u.ID)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"media": m})
		return
	}
	if !s.Analyzer.Enqueue(r.Context(), mediaID, u.ID) {
		writeErr(w, http.StatusServiceUnavailable, "AI analyzer unavailable.")
		return
	}
	m, _ := s.GetMediaByID(r.Context(), mediaID)
	writeJSON(w, http.StatusOK, map[string]any{"queued": true, "media": m})
}

func (s *Service) handleUpdateMedia(w http.ResponseWriter, r *http.Request) {
	mediaID, err := strconv.ParseInt(r.PathValue("media_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid media id.")
		return
	}
	cur, err := s.GetMediaByID(r.Context(), mediaID)
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Media not found.")
		return
	}
	var body struct {
		Scope         *string `json:"scope"`
		BoxRef        *string `json:"box_ref"`
		ClearBox      bool    `json:"clear_box"`
		LocationID    *int64  `json:"location_id"`
		DispositionID *int64  `json:"disposition_id"`
		Caption       *string `json:"caption"`
		Transcript    *string `json:"transcript"`
		VisualNotes   *string `json:"visual_notes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid JSON payload.")
		return
	}
	scope := cur.Scope
	boxID := cur.BoxID
	locID := cur.LocationID
	dispID := cur.DispositionID
	if body.Scope != nil && ValidScopes[*body.Scope] {
		scope = *body.Scope
	}
	if body.ClearBox {
		boxID = nil
	} else if body.BoxRef != nil && strings.TrimSpace(*body.BoxRef) != "" {
		id, err := s.ResolveBoxID(r.Context(), *body.BoxRef)
		if err != nil {
			writeErr(w, http.StatusNotFound, "Target box not found.")
			return
		}
		boxID = &id
		scope = "box"
	}
	if body.LocationID != nil {
		locID = body.LocationID
	}
	if body.DispositionID != nil {
		dispID = body.DispositionID
	}
	caption, trans, vis := cur.Caption, cur.Transcript, cur.VisualNotes
	if body.Caption != nil {
		caption = strings.TrimSpace(*body.Caption)
	}
	if body.Transcript != nil {
		trans = strings.TrimSpace(*body.Transcript)
	}
	if body.VisualNotes != nil {
		vis = strings.TrimSpace(*body.VisualNotes)
	}
	_, err = s.Pool.Exec(r.Context(), `
		UPDATE media_asset
		SET scope=$1, box_id=$2, location_id=$3, disposition_id=$4, caption=$5, transcript=$6, visual_notes=$7
		WHERE id=$8
	`, scope, boxID, locID, dispID, caption, trans, vis, mediaID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated, _ := s.GetMediaByID(r.Context(), mediaID)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Service) handleDeleteMedia(w http.ResponseWriter, r *http.Request) {
	mediaID, err := strconv.ParseInt(r.PathValue("media_id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid media id.")
		return
	}
	if err := s.DeleteMedia(r.Context(), mediaID); errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Media not found.")
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": mediaID})
}

func (s *Service) handleServeMedia(col string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mediaID, err := strconv.ParseInt(r.PathValue("media_id"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		var rel *string
		var mimeType string
		q := fmt.Sprintf(`SELECT %s, mime_type FROM media_asset WHERE id = $1`, col)
		if err := s.Pool.QueryRow(r.Context(), q, mediaID).Scan(&rel, &mimeType); err != nil || rel == nil || *rel == "" {
			http.NotFound(w, r)
			return
		}
		full, err := s.Storage.ResolveRel(*rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if col == "rel_path" && mimeType != "" {
			w.Header().Set("Content-Type", mimeType)
		} else if col != "rel_path" {
			w.Header().Set("Content-Type", "image/jpeg")
		}
		w.Header().Set("Cache-Control", "private, max-age=3600")
		http.ServeFile(w, r, full)
	}
}

func (s *Service) handleServeKeyframe(col string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mediaID, err1 := strconv.ParseInt(r.PathValue("media_id"), 10, 64)
		kfID, err2 := strconv.ParseInt(r.PathValue("keyframe_id"), 10, 64)
		if err1 != nil || err2 != nil {
			http.NotFound(w, r)
			return
		}
		var rel string
		q := fmt.Sprintf(`SELECT %s FROM media_keyframe WHERE id = $1 AND media_id = $2`, col)
		if err := s.Pool.QueryRow(r.Context(), q, kfID, mediaID).Scan(&rel); err != nil || rel == "" {
			http.NotFound(w, r)
			return
		}
		full, err := s.Storage.ResolveRel(rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		http.ServeFile(w, r, full)
	}
}

// --- Single-Use MCP Upload Tickets ---

func (s *Service) handleUploadViaTicketPut(w http.ResponseWriter, r *http.Request) {
	rawToken := r.PathValue("token")
	s.processTicketUpload(w, r, rawToken, false)
}

func (s *Service) handleUploadViaTicketPost(w http.ResponseWriter, r *http.Request) {
	rawToken := r.PathValue("token")
	s.processTicketUpload(w, r, rawToken, true)
}

func (s *Service) processTicketUpload(w http.ResponseWriter, r *http.Request, rawToken string, multipart bool) {
	tokenHash := security.HashToken(s.Cfg.SessionKey, rawToken)
	var ticketID int64
	var authUID *string
	var scope, kind, expectedFname, caption, transcript, visualNotes string
	var boxID, locID, dispID *int64
	var extSrc, extID, extURL *string
	var maxBytes int64
	err := s.Pool.QueryRow(r.Context(), `
		UPDATE upload_ticket
		SET consumed_at = now()
		WHERE token_hash = $1 AND consumed_at IS NULL AND expires_at > now()
		RETURNING id, auth_user_id::text, target_scope, box_id, location_id, disposition_id,
		          media_kind, expected_filename, caption, transcript, visual_notes,
		          external_source, external_id, external_url, max_bytes
	`, tokenHash).Scan(
		&ticketID, &authUID, &scope, &boxID, &locID, &dispID,
		&kind, &expectedFname, &caption, &transcript, &visualNotes,
		&extSrc, &extID, &extURL, &maxBytes,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "Upload ticket is invalid, expired, or already used.")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	var raw []byte
	var fname, ctype string
	if multipart {
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			writeErr(w, http.StatusBadRequest, "Invalid multipart upload.")
			return
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			writeErr(w, http.StatusBadRequest, "Missing file.")
			return
		}
		defer f.Close()
		raw, err = io.ReadAll(io.LimitReader(f, maxBytes+1))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		fname = hdr.Filename
		ctype = hdr.Header.Get("Content-Type")
	} else {
		raw, err = io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		ctype, _, _ = strings.Cut(r.Header.Get("Content-Type"), ";")
		fname = strings.TrimSpace(r.Header.Get("X-Filename"))
	}
	if len(raw) == 0 {
		writeErr(w, http.StatusBadRequest, "Empty upload body.")
		return
	}
	if int64(len(raw)) > maxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "Uploaded file exceeds ticket max_bytes.")
		return
	}
	if fname == "" {
		fname = expectedFname
	}
	if fname == "" {
		switch kind {
		case "video":
			fname = "upload.mp4"
		case "audio":
			fname = "upload.webm"
		default:
			fname = "upload.jpg"
		}
	}
	uid := ""
	if authUID != nil {
		uid = *authUID
	}
	saved, err := s.StoreLocalMediaBytes(r.Context(), raw, StoreMediaInput{
		Filename:       fname,
		MIMEType:       strings.TrimSpace(ctype),
		MediaKind:      kind,
		Scope:          scope,
		BoxID:          boxID,
		LocationID:     locID,
		DispositionID:  dispID,
		Caption:        caption,
		Transcript:     transcript,
		VisualNotes:    visualNotes,
		ExternalSource: extSrc,
		ExternalID:     extID,
		ExternalURL:    extURL,
		AuthUserID:     uid,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Failed to process uploaded file: "+err.Error())
		return
	}
	_, _ = s.Pool.Exec(r.Context(), `UPDATE upload_ticket SET resulting_media_id = $1 WHERE id = $2`, saved.ID, ticketID)
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "ticket_id": ticketID, "media": saved})
}

// --- Helpers ---

// detectMediaKind classifies an uploaded file as "audio", "video", or "photo".
// Audio MIME types are checked before extension matching so browser-recorded
// `audio/webm` clips named `*.webm` are always classified as audio.
func detectMediaKind(ctype, fname string) string {
	c := strings.ToLower(strings.TrimSpace(ctype))
	if base, _, ok := strings.Cut(c, ";"); ok {
		c = strings.TrimSpace(base)
	}
	if strings.HasPrefix(c, "audio/") {
		return "audio"
	}
	if strings.HasPrefix(c, "video/") {
		return "video"
	}
	if strings.HasPrefix(c, "image/") {
		return "photo"
	}
	ext := strings.ToLower(filepath.Ext(fname))
	switch ext {
	case ".mp3", ".m4a", ".wav", ".ogg", ".oga", ".opus", ".aac", ".flac", ".amr", ".3gp":
		return "audio"
	case ".mp4", ".mov", ".webm", ".m4v", ".mkv":
		return "video"
	}
	return "photo"
}

func decodeJSON(r *http.Request, dst any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(dst)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, detail string) {
	writeJSON(w, code, map[string]any{"detail": detail, "error": detail})
}

func parseQueryInt(raw string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && v > 0 {
		return v
	}
	return def
}

func parseQueryInt64Ptr(raw string) *int64 {
	if v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil {
		return &v
	}
	return nil
}

func parseQueryFloatPtr(raw string) *float64 {
	if v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil {
		return &v
	}
	return nil
}
