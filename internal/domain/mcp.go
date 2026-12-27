package domain

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
)

//go:embed ui_apps/box-card.html
var boxCardHTML string

//go:embed ui_apps/search-results.html
var searchResultsHTML string

const (
	boxCardURI     = "ui://boxes/box-card.html"
	searchBoardURI = "ui://boxes/search-results.html"
)

const mcpInstructions = `Boxes is the central household database for moving boxes, storage locations, box contents, photos/videos, and donated/sold items. Users write or stick giant box numbers on boxes, capture photos or narrated walkthrough videos (uploaded via the Boxes PWA or Android Share → Boxes, where the server automatically watches videos, transcribes narration, and catalogs items), and use Gemini or Antigravity via MCP to search, inspect, and update them.

=== WORKFLOW 1: INGESTING NEW BOX PHOTOS, VIDEOS & DONATIONS ===
1. Videos and photos uploaded directly into Boxes are automatically watched, transcribed, and cataloged server-side; call analyze_media(media_id) to trigger or re-run analysis on any stored video/photo.
2. When reviewing photos from Google Photos:
   - Check get_ingest_watermark("google_photos_moving") to see where the last review stopped.
   - BOX PHOTOS: Read the giant box number (handwritten or printed). Call upsert_box(...) to create/update the box, and add_box_items(..., source="ai") with every visible item (include color_details and category).
   - STORAGE UNIT OVERVIEW PHOTOS: Attach with scope="location" and location_name=...; read all visible giant box numbers in the stack and call tag_boxes_in_location_photo(media_id, tags=[{box_number, position_hint}]) so each box records its shelf/stack spot (e.g. "bottom-left, under Box 19").
   - DONATED / SOLD / LOOSE PILES: Call record_disposition(...) or update_disposition(...) for existing snapped photos in list_dispositions().
3. SAVING MEDIA & RICH VISUAL NOTES:
   - Always include rich visual_notes describing EVERY visible object, color, fabric, and background item (even items not explicitly named) so future searches like "green tablecloth" succeed.
   - If your client can HTTP-upload raw files (e.g. Antigravity), call create_upload_ticket(...) and PUT the photo/video bytes to the returned single-use upload_url.
   - If your client cannot push raw binary bytes (e.g. Gemini), call attach_media_record(external_source="google_photos", external_id=..., external_url=..., transcript=..., visual_notes=...).
4. GOOGLE PHOTOS CLEANUP (IMPORTANT):
   - Once a moving photo or video has been processed and recorded in Boxes, add it to the dedicated Moving album in Google Photos AND archive it from the main Google Photos feed/timeline so box pictures and videos do not clutter the family's main Google Photos UI.
5. Call set_ingest_watermark("google_photos_moving", cursor_value=...) when done.

=== WORKFLOW 2: FINDING ITEMS ("Where did we pack X?") ===
1. Start with search_inventory(query) (fuzzy searches boxes, items, video transcripts, visual_notes, locations, and donated/sold records). Also check list_dispositions() in case the item was donated or sold.
2. If not listed in text (e.g. "green tablecloth"), call list_media(...) and get_contact_sheet(media_ids=...) to visually scan up to 9 labeled box photos or video keyframes in one image, then call get_photo(media_id, keyframe_id?) to zoom in on likely matches.
3. Reply with your best estimate, box number, storage location + position_hint, direct box_url, and the specific photo/video/timestamp where you spotted it. Offer to add the newly spotted item via add_box_items.

Call get_workflow_guide() anytime to retrieve this full operating guide.`

// RegisterMCP configures server metadata (including Boxes icons), registers ui:// MCP Apps,
// and mounts all 20 Boxes domain MCP tools onto the mwap MCP server.
func (s *Service) RegisterMCP(srv *mcp.Server) {
	origin := strings.TrimRight(s.Cfg.PublicOrigin, "/")
	var icons []mcp.Icon
	if origin != "" {
		icons = []mcp.Icon{
			{Src: origin + "/mcp-icon.png", MIMEType: "image/png", Sizes: []string{"512x512"}},
			{Src: origin + "/icon-192.png", MIMEType: "image/png", Sizes: []string{"192x192"}},
			{Src: origin + "/logo.svg", MIMEType: "image/svg+xml", Sizes: []string{"any"}},
		}
	}
	srv.SetServerInfo(mcp.ServerInfo{
		Name:         "boxes",
		Title:        "Boxes",
		Version:      "1.0.0",
		Description:  "Household moving & storage box tracker with QR labels, AI video cataloging, and visual search.",
		WebsiteURL:   origin,
		Icons:        icons,
		Instructions: mcpInstructions,
	})

	// MCP Apps (ui://) resources
	srv.RegisterResource(mcp.ResourceDefinition{
		URI:         boxCardURI,
		Name:        "box_card",
		Title:       "Boxes Inspector Card",
		Description: "Interactive card showing box details, items, storage location, inline thumbnails, and quick add-item controls.",
		MIMEType:    "text/html;profile=mcp-app",
		Read: func(_ context.Context, _ *mcp.Principal) (string, error) {
			return boxCardHTML, nil
		},
	})
	srv.RegisterResource(mcp.ResourceDefinition{
		URI:         searchBoardURI,
		Name:        "search_results",
		Title:       "Boxes Search Board",
		Description: "Interactive search board for boxes, donated/sold dispositions, and media transcripts.",
		MIMEType:    "text/html;profile=mcp-app",
		Read: func(_ context.Context, _ *mcp.Principal) (string, error) {
			return searchResultsHTML, nil
		},
	})

	// 1. search_inventory (with MCP App view)
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "search_inventory",
		Description:   "Fuzzy full-text search across boxes, items, video transcripts, visual_notes, storage locations, and donated/sold items.",
		RequiredScope: mcp.ScopeRead,
		Meta:          map[string]any{"ui": map[string]any{"resourceUri": searchBoardURI}},
		InputSchema: objSchema(map[string]any{
			"query": map[string]any{"type": "string", "description": "Search query (item name, color, room, box #, etc.)"},
			"limit": map[string]any{"type": "integer", "default": 20},
		}, "query"),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				Query string `json:"query"`
				Limit int    `json:"limit"`
			}
			_ = json.Unmarshal(raw, &p)
			res, err := s.SearchInventory(ctx, p.Query, p.Limit)
			if err != nil {
				return nil, err
			}
			payload := map[string]any{
				"query":        res.Query,
				"boxes":        res.Boxes,
				"dispositions": res.Dispositions,
				"media":        res.Media,
				"app_origin":   origin,
			}
			b, _ := json.Marshal(payload)
			return &mcp.ToolResult{
				Content:           []mcp.ContentBlock{{Type: "text", Text: string(b)}},
				StructuredContent: payload,
			}, nil
		},
	})

	// 2. get_box (with MCP App view)
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "get_box",
		Description:   "Fetch complete details for a box by box number, short_code, id, or QR URL (items, photos/videos, keyframes, and wall photos where it was spotted).",
		RequiredScope: mcp.ScopeRead,
		Meta:          map[string]any{"ui": map[string]any{"resourceUri": boxCardURI}},
		InputSchema: objSchema(map[string]any{
			"box_ref": map[string]any{"type": "string", "description": "Box number (e.g. '14'), short_code, or URL"},
		}, "box_ref"),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				BoxRef string `json:"box_ref"`
			}
			_ = json.Unmarshal(raw, &p)
			boxID, err := s.ResolveBoxID(ctx, p.BoxRef)
			if err != nil {
				return nil, fmt.Errorf("box %q not found", p.BoxRef)
			}
			det, err := s.GetBoxDetail(ctx, boxID)
			if err != nil {
				return nil, err
			}
			det.BoxURL = origin + "/b/" + det.ShortCode
			if det.BoxNumber != nil {
				det.BoxURL = fmt.Sprintf("%s/b/%d", origin, *det.BoxNumber)
			}
			b, _ := json.Marshal(det)
			return &mcp.ToolResult{
				Content:           []mcp.ContentBlock{{Type: "text", Text: string(b)}},
				StructuredContent: det,
			}, nil
		},
	})

	// 3. get_workflow_guide
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "get_workflow_guide",
		Description:   "Return the complete operating guide for using Boxes with Google Photos, video cataloging, and visual search.",
		RequiredScope: mcp.ScopeRead,
		Handler: func(_ context.Context, _ *mcp.Principal, _ json.RawMessage) (any, error) {
			return map[string]any{
				"app_name":     "Boxes",
				"app_origin":   origin,
				"instructions": mcpInstructions,
			}, nil
		},
	})

	// 4. list_boxes
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "list_boxes",
		Description:   "List moving boxes with optional status, location_id, or category_room filters.",
		RequiredScope: mcp.ScopeRead,
		InputSchema: objSchema(map[string]any{
			"status":             map[string]any{"type": "string"},
			"location_id":        map[string]any{"type": "integer"},
			"category_room":      map[string]any{"type": "string"},
			"include_unassigned": map[string]any{"type": "boolean"},
			"limit":              map[string]any{"type": "integer", "default": 100},
		}),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				Status            string `json:"status"`
				LocationID        *int64 `json:"location_id"`
				CategoryRoom      string `json:"category_room"`
				IncludeUnassigned bool   `json:"include_unassigned"`
				Limit             int    `json:"limit"`
			}
			_ = json.Unmarshal(raw, &p)
			list, err := s.ListBoxes(ctx, p.Status, p.LocationID, p.CategoryRoom, p.IncludeUnassigned, p.Limit)
			if err != nil {
				return nil, err
			}
			return map[string]any{"boxes": list, "count": len(list)}, nil
		},
	})

	// 5. list_locations
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "list_locations",
		Description:   "List all storage facilities and zones with box/photo counts and facility details.",
		RequiredScope: mcp.ScopeRead,
		Handler: func(ctx context.Context, _ *mcp.Principal, _ json.RawMessage) (any, error) {
			locs, err := s.ListLocations(ctx)
			if err != nil {
				return nil, err
			}
			return map[string]any{"locations": locs}, nil
		},
	})

	// 6. get_location
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "get_location",
		Description:   "Get storage location details, boxes stored there, and wide wall overview photos with box tags.",
		RequiredScope: mcp.ScopeRead,
		InputSchema:   objSchema(map[string]any{"location_id": map[string]any{"type": "integer"}}, "location_id"),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				LocationID int64 `json:"location_id"`
			}
			_ = json.Unmarshal(raw, &p)
			return s.GetLocationDetail(ctx, p.LocationID)
		},
	})

	// 7. list_dispositions
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "list_dispositions",
		Description:   "List donated, sold, trashed, loose-in-storage, or kept-with-us items and their photos.",
		RequiredScope: mcp.ScopeRead,
		InputSchema: objSchema(map[string]any{
			"disposition": map[string]any{"type": "string"},
			"limit":       map[string]any{"type": "integer", "default": 100},
		}),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				Disposition string `json:"disposition"`
				Limit       int    `json:"limit"`
			}
			_ = json.Unmarshal(raw, &p)
			list, err := s.ListDispositions(ctx, p.Disposition, p.Limit)
			if err != nil {
				return nil, err
			}
			return map[string]any{"dispositions": list, "count": len(list)}, nil
		},
	})

	// 8. list_media
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "list_media",
		Description:   "List photos and videos with keyframes, transcripts, and visual_notes (filter by scope, box_ref, location_id, or disposition_id).",
		RequiredScope: mcp.ScopeRead,
		InputSchema: objSchema(map[string]any{
			"scope":          map[string]any{"type": "string"},
			"box_ref":        map[string]any{"type": "string"},
			"location_id":    map[string]any{"type": "integer"},
			"disposition_id": map[string]any{"type": "integer"},
			"limit":          map[string]any{"type": "integer", "default": 50},
		}),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				Scope         string `json:"scope"`
				BoxRef        string `json:"box_ref"`
				LocationID    *int64 `json:"location_id"`
				DispositionID *int64 `json:"disposition_id"`
				Limit         int    `json:"limit"`
			}
			_ = json.Unmarshal(raw, &p)
			var boxID *int64
			if strings.TrimSpace(p.BoxRef) != "" {
				if id, err := s.ResolveBoxID(ctx, p.BoxRef); err == nil {
					boxID = &id
				} else {
					return map[string]any{"media": []MediaAsset{}}, nil
				}
			}
			list, err := s.ListMediaForScope(ctx, p.Scope, boxID, p.LocationID, p.DispositionID, p.Limit)
			if err != nil {
				return nil, err
			}
			return map[string]any{"media": list, "count": len(list)}, nil
		},
	})

	// 9. get_photo (returns inline base64 JPEG image block + metadata)
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "get_photo",
		Description:   "Retrieve an inline JPEG photo (or specific video keyframe) for visual inspection.",
		RequiredScope: mcp.ScopeRead,
		InputSchema: objSchema(map[string]any{
			"media_id":    map[string]any{"type": "integer"},
			"keyframe_id": map[string]any{"type": "integer"},
			"size":        map[string]any{"type": "string", "enum": []string{"thumb", "medium", "original"}, "default": "medium"},
		}, "media_id"),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				MediaID    int64  `json:"media_id"`
				KeyframeID *int64 `json:"keyframe_id"`
				Size       string `json:"size"`
			}
			_ = json.Unmarshal(raw, &p)
			if p.Size == "" {
				p.Size = "medium"
			}
			var rel *string
			if p.KeyframeID != nil {
				col := "rel_path"
				if p.Size == "thumb" {
					col = "thumb_path"
				}
				var r string
				if err := s.Pool.QueryRow(ctx, fmt.Sprintf(`SELECT %s FROM media_keyframe WHERE id=$1 AND media_id=$2`, col), *p.KeyframeID, p.MediaID).Scan(&r); err != nil {
					return nil, errors.New("keyframe not found")
				}
				rel = &r
			} else {
				var rOrig, rMed, rThumb *string
				if err := s.Pool.QueryRow(ctx, `SELECT rel_path, medium_path, thumb_path FROM media_asset WHERE id=$1`, p.MediaID).Scan(&rOrig, &rMed, &rThumb); err != nil {
					return nil, errors.New("media not found")
				}
				switch p.Size {
				case "thumb":
					rel = firstStrPtr(rThumb, rMed, rOrig)
				case "original":
					rel = firstStrPtr(rOrig, rMed, rThumb)
				default:
					rel = firstStrPtr(rMed, rThumb, rOrig)
				}
			}
			if rel == nil || *rel == "" {
				return nil, errors.New("media has no locally stored image")
			}
			full, err := s.Storage.ResolveRel(*rel)
			if err != nil {
				return nil, err
			}
			imgBytes, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}
			m, _ := s.GetMediaByID(ctx, p.MediaID)
			metaBytes, _ := json.Marshal(m)
			return &mcp.ToolResult{
				Content: []mcp.ContentBlock{
					{Type: "image", Data: base64.StdEncoding.EncodeToString(imgBytes), MIMEType: "image/jpeg"},
					{Type: "text", Text: string(metaBytes)},
				},
			}, nil
		},
	})

	// 10. get_contact_sheet (up to 9 labeled thumbnails in one JPEG grid)
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "get_contact_sheet",
		Description:   "Generate a 3x3 labeled JPEG contact sheet of up to 9 photos or video keyframes for fast visual scanning.",
		RequiredScope: mcp.ScopeRead,
		InputSchema: objSchema(map[string]any{
			"media_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
			"scope":     map[string]any{"type": "string"},
			"limit":     map[string]any{"type": "integer", "default": 9},
		}),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				MediaIDs []int64 `json:"media_ids"`
				Scope    string  `json:"scope"`
				Limit    int     `json:"limit"`
			}
			_ = json.Unmarshal(raw, &p)
			if p.Limit <= 0 || p.Limit > 9 {
				p.Limit = 9
			}
			var ids []int64
			if len(p.MediaIDs) > 0 {
				ids = p.MediaIDs
				if len(ids) > 9 {
					ids = ids[:9]
				}
			} else {
				list, err := s.ListMediaForScope(ctx, p.Scope, nil, nil, nil, p.Limit)
				if err != nil {
					return nil, err
				}
				for _, m := range list {
					ids = append(ids, m.ID)
				}
			}
			var tiles []ContactSheetTile
			for _, mid := range ids {
				var rel, med, thumb *string
				var boxID *int64
				var scope, caption string
				if err := s.Pool.QueryRow(ctx, `SELECT rel_path, medium_path, thumb_path, box_id, scope, caption FROM media_asset WHERE id=$1`, mid).
					Scan(&rel, &med, &thumb, &boxID, &scope, &caption); err != nil {
					continue
				}
				chosen := firstStrPtr(thumb, med, rel)
				if chosen == nil || *chosen == "" {
					continue
				}
				full, err := s.Storage.ResolveRel(*chosen)
				if err != nil {
					continue
				}
				label := fmt.Sprintf("#m%d (%s)", mid, scope)
				if boxID != nil {
					var bn *int
					if s.Pool.QueryRow(ctx, `SELECT box_number FROM box WHERE id=$1`, *boxID).Scan(&bn) == nil && bn != nil {
						label = fmt.Sprintf("Box #%d (m%d)", *bn, mid)
					}
				}
				if caption != "" {
					label += " " + truncateStr(caption, 26)
				}
				tiles = append(tiles, ContactSheetTile{Label: label, Path: full})
			}
			sheet, err := BuildContactSheet(tiles)
			if err != nil {
				return nil, err
			}
			return &mcp.ToolResult{
				Content: []mcp.ContentBlock{
					{Type: "image", Data: base64.StdEncoding.EncodeToString(sheet), MIMEType: "image/jpeg"},
					{Type: "text", Text: fmt.Sprintf("Contact sheet with %d tile(s)", len(tiles))},
				},
			}, nil
		},
	})

	// 11. upsert_box
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "upsert_box",
		Description:   "Create or update a moving box by box_number or short_code.",
		RequiredScope: mcp.ScopeWrite,
		InputSchema: objSchema(map[string]any{
			"box_number":    map[string]any{"type": "integer"},
			"short_code":    map[string]any{"type": "string"},
			"title":         map[string]any{"type": "string"},
			"category_room": map[string]any{"type": "string"},
			"status":        map[string]any{"type": "string"},
			"is_fragile":    map[string]any{"type": "boolean"},
			"is_priority":   map[string]any{"type": "boolean"},
			"location_id":   map[string]any{"type": "integer"},
			"location_name": map[string]any{"type": "string"},
			"position_hint": map[string]any{"type": "string"},
			"notes":         map[string]any{"type": "string"},
		}),
		Handler: func(ctx context.Context, principal *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				BoxNumber    *int    `json:"box_number"`
				ShortCode    string  `json:"short_code"`
				Title        *string `json:"title"`
				CategoryRoom *string `json:"category_room"`
				Status       *string `json:"status"`
				IsFragile    *bool   `json:"is_fragile"`
				IsPriority   *bool   `json:"is_priority"`
				LocationID   *int64  `json:"location_id"`
				LocationName string  `json:"location_name"`
				PositionHint *string `json:"position_hint"`
				Notes        *string `json:"notes"`
			}
			_ = json.Unmarshal(raw, &p)
			id, err := s.UpsertBox(ctx, UpsertBoxInput{
				BoxNumber:    p.BoxNumber,
				ShortCode:    p.ShortCode,
				Title:        p.Title,
				CategoryRoom: p.CategoryRoom,
				Status:       p.Status,
				IsFragile:    p.IsFragile,
				IsPriority:   p.IsPriority,
				LocationID:   p.LocationID,
				LocationName: p.LocationName,
				PositionHint: p.PositionHint,
				Notes:        p.Notes,
				AuthUserID:   principal.UserID,
			})
			if err != nil {
				return nil, err
			}
			return s.GetBoxDetail(ctx, id)
		},
	})

	// 12. add_box_items
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "add_box_items",
		Description:   "Add one or more items to a box (deduplicates exact AI item names automatically).",
		RequiredScope: mcp.ScopeWrite,
		InputSchema: objSchema(map[string]any{
			"box_ref": map[string]any{"type": "string"},
			"items":   map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"source":  map[string]any{"type": "string", "default": "ai"},
		}, "box_ref", "items"),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				BoxRef string            `json:"box_ref"`
				Items  []NewBoxItemInput `json:"items"`
				Source string            `json:"source"`
			}
			_ = json.Unmarshal(raw, &p)
			boxID, err := s.ResolveBoxID(ctx, p.BoxRef)
			if err != nil {
				return nil, fmt.Errorf("box %q not found", p.BoxRef)
			}
			if p.Source == "" {
				p.Source = "ai"
			}
			added, err := s.AddItemsToBox(ctx, boxID, p.Items, p.Source)
			if err != nil {
				return nil, err
			}
			return map[string]any{"box_id": boxID, "added": added, "added_count": len(added)}, nil
		},
	})

	// 13. record_disposition
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "record_disposition",
		Description:   "Record a donated, sold, trashed, loose-in-storage, or kept-with-us item.",
		RequiredScope: mcp.ScopeWrite,
		InputSchema: objSchema(map[string]any{
			"name":               map[string]any{"type": "string"},
			"disposition":        map[string]any{"type": "string"},
			"location_name":      map[string]any{"type": "string"},
			"color_details":      map[string]any{"type": "string"},
			"recipient_or_buyer": map[string]any{"type": "string"},
			"price_cents":        map[string]any{"type": "integer"},
			"notes":              map[string]any{"type": "string"},
		}, "name", "disposition"),
		Handler: func(ctx context.Context, principal *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				Name             string `json:"name"`
				Disposition      string `json:"disposition"`
				LocationName     string `json:"location_name"`
				ColorDetails     string `json:"color_details"`
				RecipientOrBuyer string `json:"recipient_or_buyer"`
				PriceCents       *int   `json:"price_cents"`
				Notes            string `json:"notes"`
			}
			_ = json.Unmarshal(raw, &p)
			if !ValidDispositions[p.Disposition] {
				return nil, errors.New("invalid disposition")
			}
			var locID *int64
			if strings.TrimSpace(p.LocationName) != "" {
				if loc, err := s.ResolveOrCreateLocation(ctx, p.LocationName); err == nil {
					locID = &loc.ID
				}
			}
			var id int64
			err := s.Pool.QueryRow(ctx, `
				INSERT INTO disposition_item (name, disposition, location_id, color_details, recipient_or_buyer, price_cents, notes, source, auth_user_id)
				VALUES ($1, $2, $3, $4, $5, $6, $7, 'ai', $8::uuid) RETURNING id
			`, strings.TrimSpace(p.Name), p.Disposition, locID, strings.TrimSpace(p.ColorDetails), strings.TrimSpace(p.RecipientOrBuyer), p.PriceCents, strings.TrimSpace(p.Notes), nullableUUID(principal.UserID)).Scan(&id)
			if err != nil {
				return nil, err
			}
			return map[string]any{"id": id, "name": p.Name, "disposition": p.Disposition}, nil
		},
	})

	// 14. update_disposition
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "update_disposition",
		Description:   "Update an existing disposition record (e.g., to label a snapped Donated/Sold photo).",
		RequiredScope: mcp.ScopeWrite,
		InputSchema: objSchema(map[string]any{
			"disposition_id":     map[string]any{"type": "integer"},
			"name":               map[string]any{"type": "string"},
			"disposition":        map[string]any{"type": "string"},
			"color_details":      map[string]any{"type": "string"},
			"recipient_or_buyer": map[string]any{"type": "string"},
			"price_cents":        map[string]any{"type": "integer"},
			"notes":              map[string]any{"type": "string"},
		}, "disposition_id"),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				DispositionID    int64   `json:"disposition_id"`
				Name             *string `json:"name"`
				Disposition      *string `json:"disposition"`
				ColorDetails     *string `json:"color_details"`
				RecipientOrBuyer *string `json:"recipient_or_buyer"`
				PriceCents       *int    `json:"price_cents"`
				Notes            *string `json:"notes"`
			}
			_ = json.Unmarshal(raw, &p)
			_, err := s.Pool.Exec(ctx, `
				UPDATE disposition_item
				SET name = COALESCE(NULLIF($1, ''), name),
				    disposition = COALESCE(NULLIF($2, ''), disposition),
				    color_details = COALESCE($3, color_details),
				    recipient_or_buyer = COALESCE($4, recipient_or_buyer),
				    price_cents = COALESCE($5, price_cents),
				    notes = COALESCE($6, notes),
				    updated_at = now()
				WHERE id = $7
			`, p.Name, p.Disposition, p.ColorDetails, p.RecipientOrBuyer, p.PriceCents, p.Notes, p.DispositionID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "disposition_id": p.DispositionID}, nil
		},
	})

	// 15. tag_boxes_in_location_photo
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "tag_boxes_in_location_photo",
		Description:   "Tag giant box numbers visible in a wide storage-unit wall photo and update each box's location/position_hint.",
		RequiredScope: mcp.ScopeWrite,
		InputSchema: objSchema(map[string]any{
			"media_id":            map[string]any{"type": "integer"},
			"tags":                map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"update_box_location": map[string]any{"type": "boolean", "default": true},
		}, "media_id", "tags"),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				MediaID           int64              `json:"media_id"`
				Tags              []PhotoBoxTagInput `json:"tags"`
				UpdateBoxLocation *bool              `json:"update_box_location"`
			}
			_ = json.Unmarshal(raw, &p)
			upd := true
			if p.UpdateBoxLocation != nil {
				upd = *p.UpdateBoxLocation
			}
			tagged, err := s.TagBoxesInLocationPhoto(ctx, p.MediaID, p.Tags, upd)
			if err != nil {
				return nil, err
			}
			return map[string]any{"media_id": p.MediaID, "tags": tagged}, nil
		},
	})

	// 16. create_upload_ticket
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "create_upload_ticket",
		Description:   "Mint a 15-minute single-use upload_url so an AI client or script can HTTP PUT raw photo/video/audio bytes directly into Boxes.",
		RequiredScope: mcp.ScopeWrite,
		InputSchema: objSchema(map[string]any{
			"target_scope":      map[string]any{"type": "string", "enum": []string{"box", "location", "disposition", "inbox"}},
			"media_kind":        map[string]any{"type": "string", "enum": []string{"photo", "video", "audio"}},
			"box_ref":           map[string]any{"type": "string"},
			"location_id":       map[string]any{"type": "integer"},
			"location_name":     map[string]any{"type": "string"},
			"disposition_id":    map[string]any{"type": "integer"},
			"expected_filename": map[string]any{"type": "string"},
			"caption":           map[string]any{"type": "string"},
			"transcript":        map[string]any{"type": "string"},
			"visual_notes":      map[string]any{"type": "string"},
		}, "target_scope", "media_kind"),
		Handler: func(ctx context.Context, principal *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				TargetScope      string `json:"target_scope"`
				MediaKind        string `json:"media_kind"`
				BoxRef           string `json:"box_ref"`
				LocationID       *int64 `json:"location_id"`
				LocationName     string `json:"location_name"`
				DispositionID    *int64 `json:"disposition_id"`
				ExpectedFilename string `json:"expected_filename"`
				Caption          string `json:"caption"`
				Transcript       string `json:"transcript"`
				VisualNotes      string `json:"visual_notes"`
			}
			_ = json.Unmarshal(raw, &p)
			var boxID *int64
			if strings.TrimSpace(p.BoxRef) != "" {
				id, err := s.ResolveBoxID(ctx, p.BoxRef)
				if err != nil {
					return nil, fmt.Errorf("box %q not found", p.BoxRef)
				}
				boxID = &id
			}
			locID := p.LocationID
			if locID == nil && strings.TrimSpace(p.LocationName) != "" {
				if loc, err := s.ResolveOrCreateLocation(ctx, p.LocationName); err == nil {
					locID = &loc.ID
				}
			}
			return s.CreateUploadTicket(ctx, StoreMediaInput{
				Scope:         p.TargetScope,
				MediaKind:     p.MediaKind,
				BoxID:         boxID,
				LocationID:    locID,
				DispositionID: p.DispositionID,
				Filename:      p.ExpectedFilename,
				Caption:       p.Caption,
				Transcript:    p.Transcript,
				VisualNotes:   p.VisualNotes,
				AuthUserID:    principal.UserID,
			})
		},
	})

	// 17. attach_media_record
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "attach_media_record",
		Description:   "Attach an external photo/video/audio reference (e.g. Google Photos) with transcript and visual_notes.",
		RequiredScope: mcp.ScopeWrite,
		InputSchema: objSchema(map[string]any{
			"media_kind":      map[string]any{"type": "string", "enum": []string{"photo", "video", "audio"}},
			"scope":           map[string]any{"type": "string", "enum": []string{"box", "location", "disposition", "inbox"}},
			"external_source": map[string]any{"type": "string"},
			"external_id":     map[string]any{"type": "string"},
			"external_url":    map[string]any{"type": "string"},
			"box_ref":         map[string]any{"type": "string"},
			"location_id":     map[string]any{"type": "integer"},
			"location_name":   map[string]any{"type": "string"},
			"disposition_id":  map[string]any{"type": "integer"},
			"caption":         map[string]any{"type": "string"},
			"transcript":      map[string]any{"type": "string"},
			"visual_notes":    map[string]any{"type": "string"},
		}, "media_kind", "scope", "external_source", "external_id"),
		Handler: func(ctx context.Context, principal *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				MediaKind      string `json:"media_kind"`
				Scope          string `json:"scope"`
				ExternalSource string `json:"external_source"`
				ExternalID     string `json:"external_id"`
				ExternalURL    string `json:"external_url"`
				BoxRef         string `json:"box_ref"`
				LocationID     *int64 `json:"location_id"`
				LocationName   string `json:"location_name"`
				DispositionID  *int64 `json:"disposition_id"`
				Caption        string `json:"caption"`
				Transcript     string `json:"transcript"`
				VisualNotes    string `json:"visual_notes"`
			}
			_ = json.Unmarshal(raw, &p)
			var boxID *int64
			if strings.TrimSpace(p.BoxRef) != "" {
				id, err := s.ResolveBoxID(ctx, p.BoxRef)
				if err != nil {
					if digitsOnly.MatchString(strings.TrimPrefix(strings.TrimSpace(p.BoxRef), "#")) {
						n, _ := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(p.BoxRef), "#"))
						id, err = s.UpsertBox(ctx, UpsertBoxInput{BoxNumber: &n, AuthUserID: principal.UserID})
					}
					if err != nil {
						return nil, err
					}
				}
				boxID = &id
			}
			locID := p.LocationID
			if locID == nil && strings.TrimSpace(p.LocationName) != "" {
				if loc, err := s.ResolveOrCreateLocation(ctx, p.LocationName); err == nil {
					locID = &loc.ID
				}
			}
			return s.AttachExternalMedia(ctx, StoreMediaInput{
				MediaKind:      p.MediaKind,
				Scope:          p.Scope,
				BoxID:          boxID,
				LocationID:     locID,
				DispositionID:  p.DispositionID,
				Caption:        p.Caption,
				Transcript:     p.Transcript,
				VisualNotes:    p.VisualNotes,
				ExternalSource: &p.ExternalSource,
				ExternalID:     &p.ExternalID,
				ExternalURL:    &p.ExternalURL,
				AuthUserID:     principal.UserID,
			})
		},
	})

	// 18. get_ingest_watermark
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "get_ingest_watermark",
		Description:   "Read the last processed cursor/timestamp for a scheduled photo ingestion source (e.g. 'google_photos_moving').",
		RequiredScope: mcp.ScopeRead,
		InputSchema:   objSchema(map[string]any{"source_key": map[string]any{"type": "string"}}, "source_key"),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				SourceKey string `json:"source_key"`
			}
			_ = json.Unmarshal(raw, &p)
			return s.GetIngestWatermark(ctx, p.SourceKey)
		},
	})

	// 19. set_ingest_watermark
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "set_ingest_watermark",
		Description:   "Save the last processed cursor/timestamp for a scheduled photo ingestion source.",
		RequiredScope: mcp.ScopeWrite,
		InputSchema: objSchema(map[string]any{
			"source_key":   map[string]any{"type": "string"},
			"cursor_value": map[string]any{"type": "string"},
			"metadata":     map[string]any{"type": "object"},
		}, "source_key", "cursor_value"),
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				SourceKey   string         `json:"source_key"`
				CursorValue string         `json:"cursor_value"`
				Metadata    map[string]any `json:"metadata"`
			}
			_ = json.Unmarshal(raw, &p)
			return s.SetIngestWatermark(ctx, p.SourceKey, p.CursorValue, p.Metadata)
		},
	})

	// 20. analyze_media
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "analyze_media",
		Description:   "Run server-side Gemini multimodal video/photo analysis on a stored media_asset to transcribe narration and catalog items.",
		RequiredScope: mcp.ScopeWrite,
		InputSchema:   objSchema(map[string]any{"media_id": map[string]any{"type": "integer"}}, "media_id"),
		Handler: func(ctx context.Context, principal *mcp.Principal, raw json.RawMessage) (any, error) {
			var p struct {
				MediaID int64 `json:"media_id"`
			}
			_ = json.Unmarshal(raw, &p)
			return s.Analyzer.AnalyzeMedia(ctx, p.MediaID, principal.UserID)
		},
	})
}

func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func firstStrPtr(ptrs ...*string) *string {
	for _, p := range ptrs {
		if p != nil && *p != "" {
			return p
		}
	}
	return nil
}
