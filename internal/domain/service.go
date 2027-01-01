package domain

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jaymart1983/homelab-ops/platform/pkg/ai"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/security"
)

const (
	shortCodeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	shortCodeLength   = 6
	uploadTicketTTL   = 15 * time.Minute
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
	ErrBadInput = errors.New("invalid input")
	digitsOnly  = regexp.MustCompile(`^\d+$`)
)

// Service encapsulates all Boxes database operations, media storage, and background AI analysis.
type Service struct {
	Pool     *pgxpool.Pool
	Cfg      *config.Config
	Opts     Options
	Storage  *MediaStorage
	Analyzer *Analyzer
}

func NewService(pool *pgxpool.Pool, cfg *config.Config, opts Options, storage *MediaStorage) *Service {
	if opts.MaxUploadBytes <= 0 {
		opts.MaxUploadBytes = 1024 << 20
	}
	if strings.TrimSpace(opts.GeminiModel) == "" || opts.GeminiModel == "gemini-2.5-flash" {
		opts.GeminiModel = "gemini-3.5-flash-lite"
	}
	svc := &Service{
		Pool:    pool,
		Cfg:     cfg,
		Opts:    opts,
		Storage: storage,
	}
	svc.Analyzer = NewAnalyzer(svc)
	return svc
}

// Close shuts down background AI workers cleanly.
func (s *Service) Close() {
	if s.Analyzer != nil {
		s.Analyzer.Close()
	}
}

func (s *Service) aiConfig() ai.Config {
	cfg := ai.FromPlatformConfig(s.Cfg)
	if strings.TrimSpace(s.Opts.GeminiAPIKey) != "" {
		cfg.GeminiAPIKey = strings.TrimSpace(s.Opts.GeminiAPIKey)
	}
	if strings.TrimSpace(s.Opts.GeminiModel) != "" {
		cfg.GeminiModel = strings.TrimSpace(s.Opts.GeminiModel)
	}
	if strings.TrimSpace(cfg.AppSlug) == "" {
		cfg.AppSlug = "boxes"
	}
	return cfg
}

// AIEnabled reports whether either the agy bridge (AI_PROVIDER=agy|auto) or GEMINI_API_KEY is configured.
func (s *Service) AIEnabled() bool {
	return s.aiConfig().IsConfigured()
}

func nullableUUID(id string) *string {
	t := strings.TrimSpace(id)
	if t == "" {
		return nil
	}
	return &t
}

// --- Locations ---

func (s *Service) LocationPathMap(ctx context.Context) (map[int64]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, name, parent_id FROM storage_location`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type locNode struct {
		name     string
		parentID *int64
	}
	byID := make(map[int64]locNode)
	for rows.Next() {
		var id int64
		var n locNode
		if err := rows.Scan(&id, &n.name, &n.parentID); err != nil {
			return nil, err
		}
		byID[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	paths := make(map[int64]string, len(byID))
	for id := range byID {
		var parts []string
		seen := make(map[int64]bool)
		cur := id
		for {
			node, ok := byID[cur]
			if !ok || seen[cur] {
				break
			}
			seen[cur] = true
			parts = append(parts, node.name)
			if node.parentID == nil {
				break
			}
			cur = *node.parentID
		}
		for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
			parts[i], parts[j] = parts[j], parts[i]
		}
		paths[id] = strings.Join(parts, " › ")
	}
	return paths, nil
}

func (s *Service) ResolveOrCreateLocation(ctx context.Context, rawName string) (*StorageLocation, error) {
	parts := splitLocationPath(rawName)
	if len(parts) == 0 {
		return nil, fmt.Errorf("%w: location name cannot be empty", ErrBadInput)
	}
	var parentID *int64
	var last StorageLocation
	for _, part := range parts {
		var err error
		if parentID == nil {
			err = s.Pool.QueryRow(ctx, `
				SELECT id, name, parent_id, description, sort_order, address, phone, unit_number, gate_code, hours, website, latitude, longitude, place_id
				FROM storage_location WHERE parent_id IS NULL AND lower(name) = lower($1) LIMIT 1
			`, part).Scan(&last.ID, &last.Name, &last.ParentID, &last.Description, &last.SortOrder, &last.Address, &last.Phone, &last.UnitNumber, &last.GateCode, &last.Hours, &last.Website, &last.Latitude, &last.Longitude, &last.PlaceID)
		} else {
			err = s.Pool.QueryRow(ctx, `
				SELECT id, name, parent_id, description, sort_order, address, phone, unit_number, gate_code, hours, website, latitude, longitude, place_id
				FROM storage_location WHERE parent_id = $1 AND lower(name) = lower($2) LIMIT 1
			`, *parentID, part).Scan(&last.ID, &last.Name, &last.ParentID, &last.Description, &last.SortOrder, &last.Address, &last.Phone, &last.UnitNumber, &last.GateCode, &last.Hours, &last.Website, &last.Latitude, &last.Longitude, &last.PlaceID)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			err = s.Pool.QueryRow(ctx, `
				INSERT INTO storage_location (name, parent_id) VALUES ($1, $2)
				RETURNING id, name, parent_id, description, sort_order, address, phone, unit_number, gate_code, hours, website, latitude, longitude, place_id
			`, part, parentID).Scan(&last.ID, &last.Name, &last.ParentID, &last.Description, &last.SortOrder, &last.Address, &last.Phone, &last.UnitNumber, &last.GateCode, &last.Hours, &last.Website, &last.Latitude, &last.Longitude, &last.PlaceID)
		}
		if err != nil {
			return nil, err
		}
		idCopy := last.ID
		parentID = &idCopy
	}
	paths, _ := s.LocationPathMap(ctx)
	last.Path = paths[last.ID]
	if last.Path == "" {
		last.Path = last.Name
	}
	return &last, nil
}

func splitLocationPath(raw string) []string {
	s := strings.ReplaceAll(raw, "›", ">")
	s = strings.ReplaceAll(s, "/", ">")
	var parts []string
	for _, p := range strings.Split(s, ">") {
		if t := strings.TrimSpace(p); t != "" {
			parts = append(parts, t)
		}
	}
	return parts
}

func (s *Service) ListLocations(ctx context.Context) ([]StorageLocation, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT
			l.id, l.name, l.parent_id, l.description, l.sort_order,
			l.address, l.phone, l.unit_number, l.gate_code, l.hours, l.website, l.latitude, l.longitude, l.place_id,
			(SELECT count(*) FROM box b WHERE b.location_id = l.id) AS box_count,
			(SELECT count(*) FROM media_asset m WHERE m.location_id = l.id AND m.scope = 'location') AS photo_count
		FROM storage_location l
		ORDER BY l.sort_order ASC, l.name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	paths, _ := s.LocationPathMap(ctx)
	out := make([]StorageLocation, 0)
	for rows.Next() {
		var loc StorageLocation
		if err := rows.Scan(
			&loc.ID, &loc.Name, &loc.ParentID, &loc.Description, &loc.SortOrder,
			&loc.Address, &loc.Phone, &loc.UnitNumber, &loc.GateCode, &loc.Hours, &loc.Website,
			&loc.Latitude, &loc.Longitude, &loc.PlaceID, &loc.BoxCount, &loc.PhotoCount,
		); err != nil {
			return nil, err
		}
		loc.Path = paths[loc.ID]
		if loc.Path == "" {
			loc.Path = loc.Name
		}
		out = append(out, loc)
	}
	return out, rows.Err()
}

func (s *Service) GetLocationDetail(ctx context.Context, locID int64) (*LocationDetail, error) {
	var loc StorageLocation
	err := s.Pool.QueryRow(ctx, `
		SELECT id, name, parent_id, description, sort_order,
		       address, phone, unit_number, gate_code, hours, website, latitude, longitude, place_id
		FROM storage_location WHERE id = $1
	`, locID).Scan(
		&loc.ID, &loc.Name, &loc.ParentID, &loc.Description, &loc.SortOrder,
		&loc.Address, &loc.Phone, &loc.UnitNumber, &loc.GateCode, &loc.Hours, &loc.Website,
		&loc.Latitude, &loc.Longitude, &loc.PlaceID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	paths, _ := s.LocationPathMap(ctx)
	loc.Path = paths[loc.ID]
	if loc.Path == "" {
		loc.Path = loc.Name
	}

	bRows, err := s.Pool.Query(ctx, `
		SELECT id, box_number, short_code, title, status, position_hint
		FROM box WHERE location_id = $1 ORDER BY box_number ASC NULLS LAST
	`, locID)
	if err != nil {
		return nil, err
	}
	defer bRows.Close()
	boxes := make([]LocationBoxRef, 0)
	for bRows.Next() {
		var b LocationBoxRef
		if err := bRows.Scan(&b.ID, &b.BoxNumber, &b.ShortCode, &b.Title, &b.Status, &b.PositionHint); err != nil {
			return nil, err
		}
		boxes = append(boxes, b)
	}

	mediaList, err := s.ListMediaForScope(ctx, "location", nil, &locID, nil, 100)
	if err != nil {
		return nil, err
	}
	for i := range mediaList {
		tags, err := s.listBoxTagsForMedia(ctx, mediaList[i].ID)
		if err == nil {
			mediaList[i].BoxTags = tags
		}
	}

	return &LocationDetail{
		StorageLocation: loc,
		Boxes:           boxes,
		Media:           mediaList,
	}, nil
}

func (s *Service) DeleteLocation(ctx context.Context, locID int64) error {
	var exists int
	if err := s.Pool.QueryRow(ctx, `SELECT 1 FROM storage_location WHERE id = $1`, locID).Scan(&exists); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	// Move wall photos back to inbox before deleting so media is never orphaned.
	_, _ = s.Pool.Exec(ctx, `UPDATE media_asset SET scope = 'inbox', location_id = NULL WHERE location_id = $1 AND scope = 'location'`, locID)
	_, err := s.Pool.Exec(ctx, `DELETE FROM storage_location WHERE id = $1`, locID)
	return err
}

// --- Boxes & Items ---

func (s *Service) NextBoxNumber(ctx context.Context) (int, error) {
	var next int
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(box_number), 0) + 1 FROM box`).Scan(&next)
	return next, err
}

func (s *Service) UniqueShortCode(ctx context.Context) (string, error) {
	maxN := big.NewInt(int64(len(shortCodeAlphabet)))
	for attempt := 0; attempt < 25; attempt++ {
		var sb strings.Builder
		for i := 0; i < shortCodeLength; i++ {
			n, err := rand.Int(rand.Reader, maxN)
			if err != nil {
				return "", err
			}
			sb.WriteByte(shortCodeAlphabet[n.Int64()])
		}
		code := sb.String()
		var exists int
		err := s.Pool.QueryRow(ctx, `SELECT 1 FROM box WHERE short_code = $1`, code).Scan(&exists)
		if errors.Is(err, pgx.ErrNoRows) {
			return code, nil
		}
	}
	return "", errors.New("could not generate unique short code")
}

// ResolveBoxID resolves a box by #number, raw box_number, short_code, id, or /b/... /t/... URL.
func (s *Service) ResolveBoxID(ctx context.Context, rawRef string) (int64, error) {
	ref := strings.TrimSpace(rawRef)
	if ref == "" {
		return 0, ErrNotFound
	}
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		if u, err := url.Parse(ref); err == nil {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) >= 2 && (parts[0] == "b" || parts[0] == "t") {
				ref = parts[1]
			}
		}
	}
	ref = strings.TrimPrefix(ref, "#")

	var id int64
	if digitsOnly.MatchString(ref) {
		num, _ := strconv.ParseInt(ref, 10, 64)
		err := s.Pool.QueryRow(ctx, `SELECT id FROM box WHERE box_number = $1 LIMIT 1`, num).Scan(&id)
		if err == nil {
			return id, nil
		}
		err = s.Pool.QueryRow(ctx, `SELECT id FROM box WHERE id = $1 LIMIT 1`, num).Scan(&id)
		if err == nil {
			return id, nil
		}
		return 0, ErrNotFound
	}

	err := s.Pool.QueryRow(ctx, `SELECT id FROM box WHERE upper(short_code) = upper($1) LIMIT 1`, ref).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func (s *Service) ListBoxes(ctx context.Context, statusFilter string, locationID *int64, categoryRoom string, includeUnassigned bool, limit int) ([]BoxSummary, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	clauses := []string{"1=1"}
	args := make([]any, 0, 5)
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if !includeUnassigned && statusFilter == "" {
		clauses = append(clauses, "b.status <> 'unassigned'")
	}
	if statusFilter != "" {
		clauses = append(clauses, "b.status = "+addArg(statusFilter))
	}
	if locationID != nil {
		clauses = append(clauses, "b.location_id = "+addArg(*locationID))
	}
	if strings.TrimSpace(categoryRoom) != "" {
		clauses = append(clauses, "lower(b.category_room) = lower("+addArg(strings.TrimSpace(categoryRoom))+")")
	}
	limPH := addArg(limit)

	q := fmt.Sprintf(`
		SELECT
			b.id, b.box_number, b.short_code, b.title, b.category_room, b.status,
			b.is_fragile, b.is_priority, b.location_id, b.position_hint, b.updated_at,
			(SELECT count(*) FROM box_item i WHERE i.box_id = b.id) AS item_count,
			(SELECT count(*) FROM media_asset m WHERE m.box_id = b.id) AS media_count,
			(SELECT id FROM media_asset m2 WHERE m2.box_id = b.id AND m2.thumb_path IS NOT NULL ORDER BY m2.created_at DESC LIMIT 1) AS cover_media_id
		FROM box b
		WHERE %s
		ORDER BY b.box_number ASC NULLS LAST, b.id DESC
		LIMIT %s
	`, strings.Join(clauses, " AND "), limPH)

	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	paths, _ := s.LocationPathMap(ctx)
	out := make([]BoxSummary, 0)
	for rows.Next() {
		var b BoxSummary
		var updatedAt time.Time
		var coverID *int64
		if err := rows.Scan(
			&b.ID, &b.BoxNumber, &b.ShortCode, &b.Title, &b.CategoryRoom, &b.Status,
			&b.IsFragile, &b.IsPriority, &b.LocationID, &b.PositionHint, &updatedAt,
			&b.ItemCount, &b.MediaCount, &coverID,
		); err != nil {
			return nil, err
		}
		if b.LocationID != nil {
			b.LocationPath = paths[*b.LocationID]
		}
		if coverID != nil {
			u := fmt.Sprintf("/api/media/%d/thumb", *coverID)
			b.ThumbURL = &u
		}
		b.UpdatedAt = formatTime(updatedAt)
		out = append(out, b)
	}
	return out, rows.Err()
}

type UpsertBoxInput struct {
	BoxNumber    *int
	ShortCode    string
	Title        *string
	CategoryRoom *string
	Status       *string
	IsFragile    *bool
	IsPriority   *bool
	LocationID   *int64
	LocationName string
	PositionHint *string
	Notes        *string
	AuthUserID   string
}

func (s *Service) UpsertBox(ctx context.Context, in UpsertBoxInput) (int64, error) {
	if in.Status != nil && !ValidBoxStatuses[*in.Status] {
		return 0, fmt.Errorf("%w: invalid box status %q", ErrBadInput, *in.Status)
	}
	resolvedLocID := in.LocationID
	if resolvedLocID == nil && strings.TrimSpace(in.LocationName) != "" {
		loc, err := s.ResolveOrCreateLocation(ctx, in.LocationName)
		if err != nil {
			return 0, err
		}
		resolvedLocID = &loc.ID
	}

	var existingID int64
	var existingStatus string
	var existingNum *int
	var existingTitle, existingRoom, existingPos, existingNotes string
	var existingFragile, existingPriority bool
	var existingLocID *int64
	found := false

	scanExisting := func(q string, arg any) bool {
		err := s.Pool.QueryRow(ctx, q, arg).Scan(
			&existingID, &existingNum, &existingTitle, &existingRoom, &existingStatus,
			&existingFragile, &existingPriority, &existingLocID, &existingPos, &existingNotes,
		)
		return err == nil
	}

	if in.BoxNumber != nil {
		found = scanExisting(`SELECT id, box_number, title, category_room, status, is_fragile, is_priority, location_id, position_hint, notes FROM box WHERE box_number = $1`, *in.BoxNumber)
	}
	if !found && strings.TrimSpace(in.ShortCode) != "" {
		found = scanExisting(`SELECT id, box_number, title, category_room, status, is_fragile, is_priority, location_id, position_hint, notes FROM box WHERE upper(short_code) = upper($1)`, strings.TrimSpace(in.ShortCode))
	}

	if found {
		newNum := existingNum
		if in.BoxNumber != nil {
			newNum = in.BoxNumber
		}
		newTitle := existingTitle
		if in.Title != nil {
			newTitle = strings.TrimSpace(*in.Title)
		}
		newRoom := existingRoom
		if in.CategoryRoom != nil {
			newRoom = strings.TrimSpace(*in.CategoryRoom)
		}
		newStatus := existingStatus
		if in.Status != nil {
			newStatus = *in.Status
		} else if newNum != nil && existingStatus == "unassigned" {
			newStatus = "packing"
		}
		newFragile := existingFragile
		if in.IsFragile != nil {
			newFragile = *in.IsFragile
		}
		newPriority := existingPriority
		if in.IsPriority != nil {
			newPriority = *in.IsPriority
		}
		newLoc := existingLocID
		if resolvedLocID != nil {
			newLoc = resolvedLocID
		}
		newPos := existingPos
		if in.PositionHint != nil {
			newPos = strings.TrimSpace(*in.PositionHint)
		}
		newNotes := existingNotes
		if in.Notes != nil {
			newNotes = strings.TrimSpace(*in.Notes)
		}
		_, err := s.Pool.Exec(ctx, `
			UPDATE box
			SET box_number = $1, title = $2, category_room = $3, status = $4,
			    is_fragile = $5, is_priority = $6, location_id = $7, position_hint = $8, notes = $9, updated_at = now()
			WHERE id = $10
		`, newNum, newTitle, newRoom, newStatus, newFragile, newPriority, newLoc, newPos, newNotes, existingID)
		return existingID, err
	}

	code := strings.ToUpper(strings.TrimSpace(in.ShortCode))
	if code == "" {
		var err error
		code, err = s.UniqueShortCode(ctx)
		if err != nil {
			return 0, err
		}
	}
	num := in.BoxNumber
	if num == nil && (in.Status == nil || *in.Status != "unassigned") {
		n, err := s.NextBoxNumber(ctx)
		if err != nil {
			return 0, err
		}
		num = &n
	}
	status := "packing"
	if in.Status != nil {
		status = *in.Status
	} else if num == nil {
		status = "unassigned"
	}
	title, room, pos, notes := "", "", "", ""
	if in.Title != nil {
		title = strings.TrimSpace(*in.Title)
	}
	if in.CategoryRoom != nil {
		room = strings.TrimSpace(*in.CategoryRoom)
	}
	if in.PositionHint != nil {
		pos = strings.TrimSpace(*in.PositionHint)
	}
	if in.Notes != nil {
		notes = strings.TrimSpace(*in.Notes)
	}
	fragile := in.IsFragile != nil && *in.IsFragile
	priority := in.IsPriority != nil && *in.IsPriority

	var id int64
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO box (
			box_number, short_code, title, category_room, status,
			is_fragile, is_priority, location_id, position_hint, notes, auth_user_id
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::uuid)
		RETURNING id
	`, num, code, title, room, status, fragile, priority, resolvedLocID, pos, notes, nullableUUID(in.AuthUserID)).Scan(&id)
	return id, err
}

func (s *Service) GetBoxDetail(ctx context.Context, boxID int64) (*BoxDetail, error) {
	var d BoxDetail
	var createdAt, updatedAt time.Time
	err := s.Pool.QueryRow(ctx, `
		SELECT id, box_number, short_code, title, category_room, status,
		       is_fragile, is_priority, location_id, position_hint, notes, created_at, updated_at
		FROM box WHERE id = $1
	`, boxID).Scan(
		&d.ID, &d.BoxNumber, &d.ShortCode, &d.Title, &d.CategoryRoom, &d.Status,
		&d.IsFragile, &d.IsPriority, &d.LocationID, &d.PositionHint, &d.Notes, &createdAt, &updatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	paths, _ := s.LocationPathMap(ctx)
	if d.LocationID != nil {
		d.LocationPath = paths[*d.LocationID]
	}
	d.CreatedAt = formatTime(createdAt)
	d.UpdatedAt = formatTime(updatedAt)

	iRows, err := s.Pool.Query(ctx, `
		SELECT id, name, quantity, color_details, category, notes, source, confidence
		FROM box_item WHERE box_id = $1 ORDER BY id ASC
	`, boxID)
	if err != nil {
		return nil, err
	}
	defer iRows.Close()
	d.Items = make([]BoxItem, 0)
	for iRows.Next() {
		var it BoxItem
		if err := iRows.Scan(&it.ID, &it.Name, &it.Quantity, &it.ColorDetails, &it.Category, &it.Notes, &it.Source, &it.Confidence); err != nil {
			return nil, err
		}
		d.Items = append(d.Items, it)
	}

	mediaList, err := s.ListMediaForScope(ctx, "box", &boxID, nil, nil, 100)
	if err != nil {
		return nil, err
	}
	d.Media = mediaList
	d.ItemCount = len(d.Items)
	d.MediaCount = len(d.Media)
	for _, m := range d.Media {
		if m.ThumbURL != nil {
			d.ThumbURL = m.ThumbURL
			break
		}
	}

	// Spotted in wide storage-unit wall photos
	spRows, err := s.Pool.Query(ctx, `
		SELECT t.id, t.position_hint, t.detected_label, m.id
		FROM location_photo_box_tag t
		JOIN media_asset m ON m.id = t.media_id
		WHERE t.box_id = $1
		ORDER BY t.created_at DESC
	`, boxID)
	if err != nil {
		return nil, err
	}
	defer spRows.Close()
	d.SpottedInLocationPhotos = make([]SpottedLocationPhoto, 0)
	for spRows.Next() {
		var tagID, mediaID int64
		var posHint, detLabel string
		if err := spRows.Scan(&tagID, &posHint, &detLabel, &mediaID); err != nil {
			return nil, err
		}
		if m, err := s.GetMediaByID(ctx, mediaID); err == nil {
			locPath := ""
			if m.LocationID != nil {
				locPath = paths[*m.LocationID]
			}
			d.SpottedInLocationPhotos = append(d.SpottedInLocationPhotos, SpottedLocationPhoto{
				TagID:         tagID,
				PositionHint:  posHint,
				DetectedLabel: detLabel,
				LocationPath:  locPath,
				Media:         *m,
			})
		}
	}
	return &d, nil
}

type NewBoxItemInput struct {
	Name         string   `json:"name"`
	Quantity     int      `json:"quantity"`
	ColorDetails string   `json:"color_details"`
	Category     string   `json:"category"`
	Notes        string   `json:"notes"`
	Source       string   `json:"source"`
	Confidence   *float64 `json:"confidence"`
}

func (s *Service) AddItemsToBox(ctx context.Context, boxID int64, items []NewBoxItemInput, defaultSource string) ([]BoxItem, error) {
	if defaultSource != "manual" && defaultSource != "ai" {
		defaultSource = "manual"
	}
	existing := make(map[string]bool)
	rows, err := s.Pool.Query(ctx, `SELECT name FROM box_item WHERE box_id = $1`, boxID)
	if err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				existing[strings.ToLower(strings.TrimSpace(n))] = true
			}
		}
		rows.Close()
	}

	created := make([]BoxItem, 0, len(items))
	for _, raw := range items {
		name := strings.TrimSpace(raw.Name)
		if name == "" {
			continue
		}
		src := raw.Source
		if src != "manual" && src != "ai" {
			src = defaultSource
		}
		lower := strings.ToLower(name)
		if src == "ai" && existing[lower] {
			continue
		}
		qty := raw.Quantity
		if qty < 1 {
			qty = 1
		}
		var it BoxItem
		err := s.Pool.QueryRow(ctx, `
			INSERT INTO box_item (box_id, name, quantity, color_details, category, notes, source, confidence)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING id, name, quantity, color_details, category, notes, source, confidence
		`, boxID, name, qty, strings.TrimSpace(raw.ColorDetails), strings.TrimSpace(raw.Category), strings.TrimSpace(raw.Notes), src, raw.Confidence).
			Scan(&it.ID, &it.Name, &it.Quantity, &it.ColorDetails, &it.Category, &it.Notes, &it.Source, &it.Confidence)
		if err != nil {
			return created, err
		}
		existing[lower] = true
		created = append(created, it)
	}
	if len(created) > 0 {
		_, _ = s.Pool.Exec(ctx, `UPDATE box SET updated_at = now() WHERE id = $1`, boxID)
	}
	return created, nil
}

// --- Dispositions ---

func (s *Service) ListDispositions(ctx context.Context, kind string, limit int) ([]DispositionItem, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var rows pgx.Rows
	var err error
	if strings.TrimSpace(kind) != "" {
		rows, err = s.Pool.Query(ctx, `
			SELECT id, name, disposition, location_id, color_details, recipient_or_buyer, price_cents, notes, source, occurred_at
			FROM disposition_item WHERE disposition = $1 ORDER BY occurred_at DESC, id DESC LIMIT $2
		`, strings.TrimSpace(kind), limit)
	} else {
		rows, err = s.Pool.Query(ctx, `
			SELECT id, name, disposition, location_id, color_details, recipient_or_buyer, price_cents, notes, source, occurred_at
			FROM disposition_item ORDER BY occurred_at DESC, id DESC LIMIT $1
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	paths, _ := s.LocationPathMap(ctx)
	out := make([]DispositionItem, 0)
	for rows.Next() {
		var d DispositionItem
		var occ time.Time
		if err := rows.Scan(&d.ID, &d.Name, &d.Disposition, &d.LocationID, &d.ColorDetails, &d.RecipientOrBuyer, &d.PriceCents, &d.Notes, &d.Source, &occ); err != nil {
			return nil, err
		}
		if d.LocationID != nil {
			d.LocationPath = paths[*d.LocationID]
		}
		d.OccurredAt = formatTime(occ)
		d.Media = []MediaAsset{}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range out {
		did := out[i].ID
		if mList, err := s.ListMediaForScope(ctx, "disposition", nil, nil, &did, 20); err == nil {
			out[i].Media = mList
			for _, m := range mList {
				if m.ThumbURL != nil {
					out[i].ThumbURL = m.ThumbURL
					break
				}
			}
		}
	}
	return out, nil
}

// --- Media ---

func (s *Service) scanMediaRow(rows pgx.Rows) (MediaAsset, error) {
	var m MediaAsset
	var relPath, medPath, thumbPath *string
	var aiAnalyzed, capturedAt, createdAt *time.Time
	var pendingRaw []byte
	err := rows.Scan(
		&m.ID, &m.MediaKind, &m.Scope, &m.BoxID, &m.LocationID, &m.DispositionID,
		&m.StorageMode, &relPath, &medPath, &thumbPath,
		&m.MIMEType, &m.ByteSize, &m.DurationSec, &m.Width, &m.Height,
		&m.ExternalSource, &m.ExternalID, &m.ExternalURL,
		&m.Caption, &m.Transcript, &m.VisualNotes,
		&m.AIStatus, &m.AISummary, &m.AIError, &aiAnalyzed, &pendingRaw,
		&capturedAt, &createdAt,
	)
	if err != nil {
		return m, err
	}
	if len(pendingRaw) > 0 {
		var p PendingBoxImport
		if json.Unmarshal(pendingRaw, &p) == nil {
			if p.Items == nil {
				p.Items = []NewBoxItemInput{}
			}
			m.AIPendingImport = &p
		}
	}
	m.AIAnalyzedAt = formatTimePtr(aiAnalyzed)
	m.CapturedAt = formatTimePtr(capturedAt)
	m.CreatedAt = formatTimePtr(createdAt)
	if relPath != nil && *relPath != "" {
		u := fmt.Sprintf("/api/media/%d/file", m.ID)
		m.FileURL = &u
	}
	if medPath != nil && *medPath != "" {
		u := fmt.Sprintf("/api/media/%d/medium", m.ID)
		m.MediumURL = &u
	}
	if thumbPath != nil && *thumbPath != "" {
		u := fmt.Sprintf("/api/media/%d/thumb", m.ID)
		m.ThumbURL = &u
	}
	return m, nil
}

const mediaSelectCols = `
	id, media_kind, scope, box_id, location_id, disposition_id,
	storage_mode, rel_path, medium_path, thumb_path,
	mime_type, byte_size, duration_sec, width, height,
	external_source, external_id, external_url,
	caption, transcript, visual_notes,
	ai_status, ai_summary, ai_error, ai_analyzed_at, ai_pending_payload,
	captured_at, created_at
`

func (s *Service) attachKeyframes(ctx context.Context, m *MediaAsset) {
	if m == nil || m.MediaKind != "video" {
		return
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, frame_index, timestamp_sec, visual_notes
		FROM media_keyframe WHERE media_id = $1 ORDER BY frame_index ASC
	`, m.ID)
	if err != nil {
		return
	}
	defer rows.Close()
	kfs := make([]Keyframe, 0)
	for rows.Next() {
		var kf Keyframe
		if rows.Scan(&kf.ID, &kf.FrameIndex, &kf.TimestampSec, &kf.VisualNotes) == nil {
			kf.ImageURL = fmt.Sprintf("/api/media/%d/keyframes/%d", m.ID, kf.ID)
			kf.ThumbURL = fmt.Sprintf("/api/media/%d/keyframes/%d/thumb", m.ID, kf.ID)
			kfs = append(kfs, kf)
		}
	}
	m.Keyframes = kfs
}

func (s *Service) attachBoxRef(ctx context.Context, m *MediaAsset) {
	if m == nil || m.BoxID == nil {
		return
	}
	var num *int
	var code, title string
	if s.Pool.QueryRow(ctx, `SELECT box_number, short_code, title FROM box WHERE id = $1`, *m.BoxID).Scan(&num, &code, &title) == nil {
		m.BoxNumber = num
		m.BoxShortCode = &code
		m.BoxTitle = title
	}
}

func (s *Service) GetMediaByID(ctx context.Context, mediaID int64) (*MediaAsset, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+mediaSelectCols+` FROM media_asset WHERE id = $1`, mediaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, ErrNotFound
	}
	m, err := s.scanMediaRow(rows)
	if err != nil {
		return nil, err
	}
	rows.Close()
	s.attachKeyframes(ctx, &m)
	s.attachBoxRef(ctx, &m)
	return &m, nil
}

func (s *Service) ListMediaForScope(ctx context.Context, scope string, boxID, locationID, dispositionID *int64, limit int) ([]MediaAsset, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	clauses := []string{"1=1"}
	args := make([]any, 0, 5)
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if scope != "" {
		clauses = append(clauses, "scope = "+addArg(scope))
	}
	if boxID != nil {
		clauses = append(clauses, "box_id = "+addArg(*boxID))
	}
	if locationID != nil {
		clauses = append(clauses, "location_id = "+addArg(*locationID))
	}
	if dispositionID != nil {
		clauses = append(clauses, "disposition_id = "+addArg(*dispositionID))
	}
	limPH := addArg(limit)

	q := fmt.Sprintf(`SELECT %s FROM media_asset WHERE %s ORDER BY created_at DESC, id DESC LIMIT %s`, mediaSelectCols, strings.Join(clauses, " AND "), limPH)
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]MediaAsset, 0)
	for rows.Next() {
		m, err := s.scanMediaRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	rows.Close()
	for i := range out {
		s.attachKeyframes(ctx, &out[i])
		s.attachBoxRef(ctx, &out[i])
	}
	return out, nil
}

func (s *Service) listBoxTagsForMedia(ctx context.Context, mediaID int64) ([]MediaBoxTag, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT t.id, t.box_id, b.box_number, b.short_code, b.title, t.position_hint, t.detected_label
		FROM location_photo_box_tag t
		JOIN box b ON b.id = t.box_id
		WHERE t.media_id = $1
		ORDER BY b.box_number ASC NULLS LAST
	`, mediaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MediaBoxTag, 0)
	for rows.Next() {
		var t MediaBoxTag
		if err := rows.Scan(&t.ID, &t.BoxID, &t.BoxNumber, &t.ShortCode, &t.Title, &t.PositionHint, &t.DetectedLabel); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type PhotoBoxTagInput struct {
	BoxRef        string `json:"box_ref"`
	BoxNumber     *int   `json:"box_number"`
	PositionHint  string `json:"position_hint"`
	DetectedLabel string `json:"detected_label"`
}

func (s *Service) TagBoxesInLocationPhoto(ctx context.Context, mediaID int64, tags []PhotoBoxTagInput, updateBoxLocation bool) ([]MediaBoxTag, error) {
	var locID *int64
	err := s.Pool.QueryRow(ctx, `SELECT location_id FROM media_asset WHERE id = $1`, mediaID).Scan(&locID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	out := make([]MediaBoxTag, 0, len(tags))
	for _, t := range tags {
		var boxID int64
		ref := strings.TrimSpace(t.BoxRef)
		if ref == "" && t.BoxNumber != nil {
			ref = strconv.Itoa(*t.BoxNumber)
		}
		if ref == "" {
			continue
		}
		boxID, err = s.ResolveBoxID(ctx, ref)
		if errors.Is(err, ErrNotFound) && digitsOnly.MatchString(strings.TrimPrefix(ref, "#")) {
			num, _ := strconv.Atoi(strings.TrimPrefix(ref, "#"))
			st := "in_storage"
			boxID, err = s.UpsertBox(ctx, UpsertBoxInput{
				BoxNumber:  &num,
				Status:     &st,
				LocationID: locID,
			})
		}
		if err != nil {
			continue
		}
		pos := strings.TrimSpace(t.PositionHint)
		label := strings.TrimSpace(t.DetectedLabel)
		var tagID int64
		err = s.Pool.QueryRow(ctx, `
			INSERT INTO location_photo_box_tag (media_id, box_id, position_hint, detected_label)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (media_id, box_id) DO UPDATE
			SET position_hint = EXCLUDED.position_hint, detected_label = EXCLUDED.detected_label
			RETURNING id
		`, mediaID, boxID, pos, label).Scan(&tagID)
		if err != nil {
			continue
		}
		if updateBoxLocation && locID != nil {
			_, _ = s.Pool.Exec(ctx, `
				UPDATE box
				SET location_id = $1,
				    position_hint = CASE WHEN $2 <> '' THEN $2 ELSE position_hint END,
				    status = CASE WHEN status IN ('unassigned','packing','sealed') THEN 'in_storage' ELSE status END,
				    updated_at = now()
				WHERE id = $3
			`, *locID, pos, boxID)
		}
		var bNum *int
		var bCode, bTitle string
		_ = s.Pool.QueryRow(ctx, `SELECT box_number, short_code, title FROM box WHERE id = $1`, boxID).Scan(&bNum, &bCode, &bTitle)
		out = append(out, MediaBoxTag{
			ID:            tagID,
			BoxID:         boxID,
			BoxNumber:     bNum,
			ShortCode:     bCode,
			Title:         bTitle,
			PositionHint:  pos,
			DetectedLabel: label,
		})
	}
	return out, nil
}

type StoreMediaInput struct {
	Filename       string
	MIMEType       string
	MediaKind      string
	Scope          string
	BoxID          *int64
	LocationID     *int64
	DispositionID  *int64
	Caption        string
	Transcript     string
	VisualNotes    string
	ExternalSource *string
	ExternalID     *string
	ExternalURL    *string
	AuthUserID     string
}

func (s *Service) StoreLocalMediaBytes(ctx context.Context, raw []byte, in StoreMediaInput) (*MediaAsset, error) {
	if !ValidScopes[in.Scope] {
		return nil, fmt.Errorf("%w: invalid scope", ErrBadInput)
	}
	if !ValidMediaKinds[in.MediaKind] {
		return nil, fmt.Errorf("%w: invalid media_kind", ErrBadInput)
	}
	if in.MediaKind == "photo" {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(in.Filename)), ".")
		if ext == "" {
			ext = "jpg"
		}
		proc, err := ProcessPhotoBytes(s.Storage, raw, ext)
		if err != nil {
			return nil, err
		}
		var id int64
		err = s.Pool.QueryRow(ctx, `
			INSERT INTO media_asset (
				media_kind, scope, box_id, location_id, disposition_id,
				storage_mode, rel_path, medium_path, thumb_path,
				mime_type, byte_size, width, height,
				external_source, external_id, external_url,
				caption, transcript, visual_notes, auth_user_id
			)
			VALUES ('photo', $1, $2, $3, $4, 'local', $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18::uuid)
			RETURNING id
		`,
			in.Scope, in.BoxID, in.LocationID, in.DispositionID,
			proc.RelPath, proc.MediumPath, proc.ThumbPath,
			proc.MIMEType, proc.ByteSize, proc.Width, proc.Height,
			in.ExternalSource, in.ExternalID, in.ExternalURL,
			strings.TrimSpace(in.Caption), strings.TrimSpace(in.Transcript), strings.TrimSpace(in.VisualNotes),
			nullableUUID(in.AuthUserID),
		).Scan(&id)
		if err != nil {
			return nil, err
		}
		return s.GetMediaByID(ctx, id)
	}

	tmpExt := strings.TrimPrefix(strings.ToLower(filepath.Ext(in.Filename)), ".")
	if tmpExt == "" || len(tmpExt) > 8 || !isAlnum(tmpExt) {
		if in.MediaKind == "audio" {
			_, tmpExt = NormalizeAudioMIME(in.MIMEType, in.Filename)
		} else {
			tmpExt = "mp4"
		}
	}
	tmp, err := os.CreateTemp("", "boxes-media-*."+tmpExt)
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	_ = tmp.Close()
	return s.StoreLocalMediaFromPath(ctx, tmpPath, in)
}

func (s *Service) StoreLocalMediaFromPath(ctx context.Context, srcPath string, in StoreMediaInput) (*MediaAsset, error) {
	if !ValidScopes[in.Scope] {
		return nil, fmt.Errorf("%w: invalid scope", ErrBadInput)
	}
	if !ValidMediaKinds[in.MediaKind] {
		return nil, fmt.Errorf("%w: invalid media_kind", ErrBadInput)
	}
	if in.MediaKind == "photo" {
		raw, err := os.ReadFile(srcPath)
		if err != nil {
			return nil, err
		}
		return s.StoreLocalMediaBytes(ctx, raw, in)
	}
	if in.MediaKind == "audio" {
		aproc, err := ProcessAudioFile(ctx, s.Storage, srcPath, in.MIMEType, in.Filename)
		if err != nil {
			return nil, err
		}
		var id int64
		err = s.Pool.QueryRow(ctx, `
			INSERT INTO media_asset (
				media_kind, scope, box_id, location_id, disposition_id,
				storage_mode, rel_path,
				mime_type, byte_size, duration_sec,
				external_source, external_id, external_url,
				caption, transcript, visual_notes, auth_user_id
			)
			VALUES ('audio', $1, $2, $3, $4, 'local', $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15::uuid)
			RETURNING id
		`,
			in.Scope, in.BoxID, in.LocationID, in.DispositionID,
			aproc.RelPath,
			aproc.MIMEType, aproc.ByteSize, aproc.DurationSec,
			in.ExternalSource, in.ExternalID, in.ExternalURL,
			strings.TrimSpace(in.Caption), strings.TrimSpace(in.Transcript), strings.TrimSpace(in.VisualNotes),
			nullableUUID(in.AuthUserID),
		).Scan(&id)
		if err != nil {
			return nil, err
		}
		return s.GetMediaByID(ctx, id)
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(in.Filename)), ".")
	if ext == "" {
		ext = "mp4"
	}
	vproc, err := ProcessVideoFile(ctx, s.Storage, srcPath, in.MIMEType, ext)
	if err != nil {
		return nil, err
	}

	var id int64
	err = s.Pool.QueryRow(ctx, `
		INSERT INTO media_asset (
			media_kind, scope, box_id, location_id, disposition_id,
			storage_mode, rel_path, medium_path, thumb_path,
			mime_type, byte_size, duration_sec, width, height,
			external_source, external_id, external_url,
			caption, transcript, visual_notes, auth_user_id
		)
		VALUES ('video', $1, $2, $3, $4, 'local', $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19::uuid)
		RETURNING id
	`,
		in.Scope, in.BoxID, in.LocationID, in.DispositionID,
		vproc.RelPath, vproc.MediumPath, vproc.ThumbPath,
		vproc.MIMEType, vproc.ByteSize, vproc.DurationSec, vproc.Width, vproc.Height,
		in.ExternalSource, in.ExternalID, in.ExternalURL,
		strings.TrimSpace(in.Caption), strings.TrimSpace(in.Transcript), strings.TrimSpace(in.VisualNotes),
		nullableUUID(in.AuthUserID),
	).Scan(&id)
	if err != nil {
		return nil, err
	}
	for _, kf := range vproc.Keyframes {
		_, _ = s.Pool.Exec(ctx, `
			INSERT INTO media_keyframe (media_id, frame_index, timestamp_sec, rel_path, thumb_path)
			VALUES ($1, $2, $3, $4, $5)
		`, id, kf.FrameIndex, kf.TimestampSec, kf.RelPath, kf.ThumbPath)
	}
	return s.GetMediaByID(ctx, id)
}

func (s *Service) AttachExternalMedia(ctx context.Context, in StoreMediaInput) (*MediaAsset, error) {
	if !ValidScopes[in.Scope] || !ValidMediaKinds[in.MediaKind] {
		return nil, fmt.Errorf("%w: invalid media scope or kind", ErrBadInput)
	}
	src := ""
	if in.ExternalSource != nil {
		src = strings.TrimSpace(*in.ExternalSource)
	}
	eid := ""
	if in.ExternalID != nil {
		eid = strings.TrimSpace(*in.ExternalID)
	}
	eurl := ""
	if in.ExternalURL != nil {
		eurl = strings.TrimSpace(*in.ExternalURL)
	}
	var id int64
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO media_asset (
			media_kind, scope, box_id, location_id, disposition_id,
			storage_mode, external_source, external_id, external_url,
			caption, transcript, visual_notes, auth_user_id
		)
		VALUES ($1, $2, $3, $4, $5, 'external_ref', $6, $7, $8, $9, $10, $11, $12::uuid)
		ON CONFLICT (external_source, external_id) DO UPDATE
		SET scope = EXCLUDED.scope,
		    box_id = COALESCE(EXCLUDED.box_id, media_asset.box_id),
		    location_id = COALESCE(EXCLUDED.location_id, media_asset.location_id),
		    disposition_id = COALESCE(EXCLUDED.disposition_id, media_asset.disposition_id),
		    external_url = CASE WHEN EXCLUDED.external_url <> '' THEN EXCLUDED.external_url ELSE media_asset.external_url END,
		    caption = CASE WHEN EXCLUDED.caption <> '' THEN EXCLUDED.caption ELSE media_asset.caption END,
		    transcript = CASE WHEN EXCLUDED.transcript <> '' THEN EXCLUDED.transcript ELSE media_asset.transcript END,
		    visual_notes = CASE WHEN EXCLUDED.visual_notes <> '' THEN EXCLUDED.visual_notes ELSE media_asset.visual_notes END
		RETURNING id
	`, in.MediaKind, in.Scope, in.BoxID, in.LocationID, in.DispositionID,
		src, eid, eurl, strings.TrimSpace(in.Caption), strings.TrimSpace(in.Transcript), strings.TrimSpace(in.VisualNotes),
		nullableUUID(in.AuthUserID),
	).Scan(&id)
	if err != nil {
		return nil, err
	}
	return s.GetMediaByID(ctx, id)
}

func (s *Service) ListPendingBoxImports(ctx context.Context, limit int) ([]MediaAsset, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT `+mediaSelectCols+`
		FROM media_asset
		WHERE ai_status = 'needs_box_assignment'
		ORDER BY created_at DESC, id DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MediaAsset, 0)
	for rows.Next() {
		m, err := s.scanMediaRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	rows.Close()
	for i := range out {
		s.attachKeyframes(ctx, &out[i])
		s.attachBoxRef(ctx, &out[i])
	}
	return out, rows.Err()
}

type AssignMediaBoxInput struct {
	Mode         string            `json:"mode"` // "existing" or "new"
	BoxID        *int64            `json:"box_id"`
	BoxRef       string            `json:"box_ref"`
	BoxNumber    *int              `json:"box_number"`
	Title        string            `json:"title"`
	CategoryRoom string            `json:"category_room"`
	Status       string            `json:"status"`
	LocationID   *int64            `json:"location_id"`
	LocationName string            `json:"location_name"`
	PositionHint string            `json:"position_hint"`
	Notes        string            `json:"notes"`
	IsFragile    bool              `json:"is_fragile"`
	IsPriority   bool              `json:"is_priority"`
	Items        []NewBoxItemInput `json:"items"`
	ItemsSet     bool              `json:"-"`
	AuthUserID   string            `json:"-"`
}

// AssignMediaToBox resolves a pending (or inbox) media import by committing its media and extracted items
// to either an existing box or a newly created box.
func (s *Service) AssignMediaToBox(ctx context.Context, mediaID int64, in AssignMediaBoxInput) (*MediaAsset, *BoxDetail, []BoxItem, error) {
	media, err := s.GetMediaByID(ctx, mediaID)
	if err != nil {
		return nil, nil, nil, err
	}

	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode != "existing" && mode != "new" {
		return nil, nil, nil, fmt.Errorf("%w: mode must be 'existing' or 'new'", ErrBadInput)
	}

	itemsToAdd := in.Items
	if !in.ItemsSet && media.AIPendingImport != nil {
		itemsToAdd = media.AIPendingImport.Items
	}

	var targetBoxID int64
	var boxLabel string
	var actionWord string

	if mode == "existing" {
		if in.BoxID != nil {
			var bNum *int
			var bCode string
			err := s.Pool.QueryRow(ctx, `SELECT id, box_number, short_code FROM box WHERE id = $1`, *in.BoxID).
				Scan(&targetBoxID, &bNum, &bCode)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, nil, nil, ErrNotFound
			}
			if err != nil {
				return nil, nil, nil, err
			}
			if bNum != nil {
				boxLabel = fmt.Sprintf("#%d", *bNum)
			} else {
				boxLabel = bCode
			}
		} else if strings.TrimSpace(in.BoxRef) != "" {
			id, err := s.ResolveBoxID(ctx, in.BoxRef)
			if err != nil {
				return nil, nil, nil, err
			}
			targetBoxID = id
			var bNum *int
			var bCode string
			if s.Pool.QueryRow(ctx, `SELECT box_number, short_code FROM box WHERE id = $1`, targetBoxID).Scan(&bNum, &bCode) == nil {
				if bNum != nil {
					boxLabel = fmt.Sprintf("#%d", *bNum)
				} else {
					boxLabel = bCode
				}
			}
		} else {
			return nil, nil, nil, fmt.Errorf("%w: box_id or box_ref is required for existing mode", ErrBadInput)
		}
		actionWord = "Assigned to"
	} else {
		// Create a brand-new box (never overwrite an existing box number).
		if in.BoxNumber != nil {
			var exists int
			if s.Pool.QueryRow(ctx, `SELECT 1 FROM box WHERE box_number = $1`, *in.BoxNumber).Scan(&exists) == nil {
				return nil, nil, nil, fmt.Errorf("%w: Box #%d already exists", ErrConflict, *in.BoxNumber)
			}
		}
		status := strings.TrimSpace(in.Status)
		if status == "" {
			status = "packing"
		}
		if !ValidBoxStatuses[status] {
			return nil, nil, nil, fmt.Errorf("%w: invalid box status %q", ErrBadInput, status)
		}
		title := strings.TrimSpace(in.Title)
		room := strings.TrimSpace(in.CategoryRoom)
		locName := strings.TrimSpace(in.LocationName)
		posHint := strings.TrimSpace(in.PositionHint)
		notes := strings.TrimSpace(in.Notes)
		isFragile := in.IsFragile
		isPriority := in.IsPriority
		if media.AIPendingImport != nil {
			if title == "" {
				title = media.AIPendingImport.SuggestedTitle
			}
			if room == "" {
				room = media.AIPendingImport.CategoryRoom
			}
			if in.LocationID == nil && locName == "" {
				locName = media.AIPendingImport.LocationName
			}
			if posHint == "" {
				posHint = media.AIPendingImport.PositionHint
			}
		}

		resolvedLocID := in.LocationID
		if resolvedLocID == nil && locName != "" {
			loc, err := s.ResolveOrCreateLocation(ctx, locName)
			if err != nil {
				return nil, nil, nil, err
			}
			resolvedLocID = &loc.ID
		}
		code, err := s.UniqueShortCode(ctx)
		if err != nil {
			return nil, nil, nil, err
		}
		num := in.BoxNumber
		if num == nil {
			nextNum, err := s.NextBoxNumber(ctx)
			if err != nil {
				return nil, nil, nil, err
			}
			num = &nextNum
		}
		err = s.Pool.QueryRow(ctx, `
			INSERT INTO box (
				box_number, short_code, title, category_room, status,
				is_fragile, is_priority, location_id, position_hint, notes, auth_user_id
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::uuid)
			RETURNING id
		`, num, code, title, room, status, isFragile, isPriority, resolvedLocID, posHint, notes, nullableUUID(in.AuthUserID)).Scan(&targetBoxID)
		if err != nil {
			return nil, nil, nil, err
		}
		if num != nil {
			boxLabel = fmt.Sprintf("#%d", *num)
		} else {
			boxLabel = code
		}
		actionWord = "Created"
	}

	var added []BoxItem
	if len(itemsToAdd) > 0 {
		added, err = s.AddItemsToBox(ctx, targetBoxID, itemsToAdd, "ai")
		if err != nil {
			return nil, nil, nil, err
		}
	}

	itemNote := "no items added"
	if len(added) > 0 {
		itemNote = fmt.Sprintf("%d item(s) added", len(added))
	}
	summary := truncateStr(fmt.Sprintf("%s Box %s (%s)", actionWord, boxLabel, itemNote), 400)
	_, err = s.Pool.Exec(ctx, `
		UPDATE media_asset
		SET scope = 'box',
		    box_id = $1,
		    ai_status = 'done',
		    ai_pending_payload = NULL,
		    ai_summary = $2,
		    ai_error = '',
		    ai_analyzed_at = COALESCE(ai_analyzed_at, now())
		WHERE id = $3
	`, targetBoxID, summary, mediaID)
	if err != nil {
		return nil, nil, nil, err
	}

	updatedMedia, err := s.GetMediaByID(ctx, mediaID)
	if err != nil {
		return nil, nil, nil, err
	}
	detail, err := s.GetBoxDetail(ctx, targetBoxID)
	if err != nil {
		return nil, nil, nil, err
	}
	if added == nil {
		added = []BoxItem{}
	}
	return updatedMedia, detail, added, nil
}

func (s *Service) DismissPendingBoxImport(ctx context.Context, mediaID int64) (*MediaAsset, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE media_asset
		SET ai_status = 'done',
		    ai_pending_payload = NULL,
		    ai_summary = CASE WHEN ai_summary = '' THEN 'Kept in inbox (unassigned)' ELSE ai_summary END
		WHERE id = $1
	`, mediaID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return s.GetMediaByID(ctx, mediaID)
}

func (s *Service) DeleteMedia(ctx context.Context, mediaID int64) error {
	var rel, med, thumb *string
	err := s.Pool.QueryRow(ctx, `SELECT rel_path, medium_path, thumb_path FROM media_asset WHERE id = $1`, mediaID).Scan(&rel, &med, &thumb)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	kfRows, err := s.Pool.Query(ctx, `SELECT rel_path, thumb_path FROM media_keyframe WHERE media_id = $1`, mediaID)
	if err == nil {
		for kfRows.Next() {
			var kr, kt string
			if kfRows.Scan(&kr, &kt) == nil {
				s.Storage.DeleteRel(&kr)
				s.Storage.DeleteRel(&kt)
			}
		}
		kfRows.Close()
	}
	_, err = s.Pool.Exec(ctx, `DELETE FROM media_asset WHERE id = $1`, mediaID)
	if err != nil {
		return err
	}
	s.Storage.DeleteRel(rel)
	s.Storage.DeleteRel(med)
	s.Storage.DeleteRel(thumb)
	return nil
}

// --- Search ---

func (s *Service) SearchInventory(ctx context.Context, query string, limit int) (*SearchResults, error) {
	q := strings.TrimSpace(query)
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	res := &SearchResults{
		Query:        q,
		Boxes:        []BoxSummary{},
		Dispositions: []DispositionItem{},
		Media:        []MediaAsset{},
	}
	if q == "" {
		return res, nil
	}
	like := "%" + q + "%"
	paths, _ := s.LocationPathMap(ctx)

	// 1. Boxes matched by number, code, title, items, or media transcript/visual_notes
	boxRows, err := s.Pool.Query(ctx, `
		WITH matched_boxes AS (
			SELECT b.id,
				GREATEST(
					ts_rank(to_tsvector('english', coalesce(b.title,'') || ' ' || coalesce(b.category_room,'') || ' ' || coalesce(b.position_hint,'') || ' ' || coalesce(b.notes,'')), plainto_tsquery('english', $1)),
					similarity(b.title, $1),
					CASE WHEN b.box_number::text = $1 OR upper(b.short_code) = upper($1) THEN 2.0 ELSE 0.0 END
				) AS score
			FROM box b
			WHERE b.box_number::text = $1
			   OR upper(b.short_code) = upper($1)
			   OR b.title ILIKE $2 OR b.category_room ILIKE $2 OR b.notes ILIKE $2 OR b.position_hint ILIKE $2
			   OR to_tsvector('english', coalesce(b.title,'') || ' ' || coalesce(b.category_room,'') || ' ' || coalesce(b.position_hint,'') || ' ' || coalesce(b.notes,'')) @@ plainto_tsquery('english', $1)
			UNION
			SELECT i.box_id AS id,
				GREATEST(
					ts_rank(to_tsvector('english', coalesce(i.name,'') || ' ' || coalesce(i.color_details,'') || ' ' || coalesce(i.category,'') || ' ' || coalesce(i.notes,'')), plainto_tsquery('english', $1)),
					similarity(i.name, $1)
				) + 0.5 AS score
			FROM box_item i
			WHERE i.name ILIKE $2 OR i.color_details ILIKE $2 OR i.category ILIKE $2 OR i.notes ILIKE $2
			   OR to_tsvector('english', coalesce(i.name,'') || ' ' || coalesce(i.color_details,'') || ' ' || coalesce(i.category,'') || ' ' || coalesce(i.notes,'')) @@ plainto_tsquery('english', $1)
			UNION
			SELECT m.box_id AS id,
				GREATEST(
					ts_rank(to_tsvector('english', coalesce(m.caption,'') || ' ' || coalesce(m.transcript,'') || ' ' || coalesce(m.visual_notes,'')), plainto_tsquery('english', $1)),
					similarity(m.visual_notes, $1)
				) + 0.25 AS score
			FROM media_asset m
			WHERE m.box_id IS NOT NULL AND (
				m.caption ILIKE $2 OR m.transcript ILIKE $2 OR m.visual_notes ILIKE $2
				OR to_tsvector('english', coalesce(m.caption,'') || ' ' || coalesce(m.transcript,'') || ' ' || coalesce(m.visual_notes,'')) @@ plainto_tsquery('english', $1)
			)
		)
		SELECT
			b.id, b.box_number, b.short_code, b.title, b.category_room, b.status,
			b.is_fragile, b.is_priority, b.location_id, b.position_hint, b.updated_at,
			(SELECT count(*) FROM box_item bi WHERE bi.box_id = b.id) AS item_count,
			(SELECT count(*) FROM media_asset ma WHERE ma.box_id = b.id) AS media_count,
			(SELECT id FROM media_asset m2 WHERE m2.box_id = b.id AND m2.thumb_path IS NOT NULL ORDER BY m2.created_at DESC LIMIT 1) AS cover_media_id
		FROM box b
		JOIN (SELECT id, MAX(score) AS score FROM matched_boxes GROUP BY id) mb ON mb.id = b.id
		ORDER BY mb.score DESC, b.box_number ASC NULLS LAST
		LIMIT $3
	`, q, like, limit)
	if err != nil {
		return nil, err
	}
	defer boxRows.Close()
	for boxRows.Next() {
		var b BoxSummary
		var updatedAt time.Time
		var coverID *int64
		if err := boxRows.Scan(
			&b.ID, &b.BoxNumber, &b.ShortCode, &b.Title, &b.CategoryRoom, &b.Status,
			&b.IsFragile, &b.IsPriority, &b.LocationID, &b.PositionHint, &updatedAt,
			&b.ItemCount, &b.MediaCount, &coverID,
		); err != nil {
			return nil, err
		}
		if b.LocationID != nil {
			b.LocationPath = paths[*b.LocationID]
		}
		if coverID != nil {
			u := fmt.Sprintf("/api/media/%d/thumb", *coverID)
			b.ThumbURL = &u
		}
		b.UpdatedAt = formatTime(updatedAt)
		// Collect matched item names for snippet display
		mItems, _ := s.Pool.Query(ctx, `
			SELECT name FROM box_item
			WHERE box_id = $1 AND (name ILIKE $2 OR color_details ILIKE $2 OR notes ILIKE $2)
			LIMIT 5
		`, b.ID, like)
		if mItems != nil {
			for mItems.Next() {
				var name string
				if mItems.Scan(&name) == nil {
					b.MatchedItems = append(b.MatchedItems, name)
				}
			}
			mItems.Close()
		}
		res.Boxes = append(res.Boxes, b)
	}

	// 2. Dispositions
	dRows, err := s.Pool.Query(ctx, `
		SELECT id, name, disposition, location_id, color_details, recipient_or_buyer, price_cents, notes, source, occurred_at
		FROM disposition_item
		WHERE name ILIKE $2 OR color_details ILIKE $2 OR recipient_or_buyer ILIKE $2 OR notes ILIKE $2
		   OR to_tsvector('english', coalesce(name,'') || ' ' || coalesce(color_details,'') || ' ' || coalesce(recipient_or_buyer,'') || ' ' || coalesce(notes,'')) @@ plainto_tsquery('english', $1)
		ORDER BY occurred_at DESC LIMIT $3
	`, q, like, limit)
	if err == nil {
		defer dRows.Close()
		for dRows.Next() {
			var d DispositionItem
			var occ time.Time
			if dRows.Scan(&d.ID, &d.Name, &d.Disposition, &d.LocationID, &d.ColorDetails, &d.RecipientOrBuyer, &d.PriceCents, &d.Notes, &d.Source, &occ) == nil {
				if d.LocationID != nil {
					d.LocationPath = paths[*d.LocationID]
				}
				d.OccurredAt = formatTime(occ)
				d.Media = []MediaAsset{}
				res.Dispositions = append(res.Dispositions, d)
			}
		}
	}

	// 3. Matching media (transcript / visual_notes / caption)
	mRows, err := s.Pool.Query(ctx, `
		SELECT `+mediaSelectCols+`
		FROM media_asset
		WHERE caption ILIKE $2 OR transcript ILIKE $2 OR visual_notes ILIKE $2
		   OR to_tsvector('english', coalesce(caption,'') || ' ' || coalesce(transcript,'') || ' ' || coalesce(visual_notes,'')) @@ plainto_tsquery('english', $1)
		ORDER BY created_at DESC LIMIT $3
	`, q, like, limit)
	if err == nil {
		defer mRows.Close()
		for mRows.Next() {
			if m, err := s.scanMediaRow(mRows); err == nil {
				res.Media = append(res.Media, m)
			}
		}
		mRows.Close()
		for i := range res.Media {
			s.attachKeyframes(ctx, &res.Media[i])
			s.attachBoxRef(ctx, &res.Media[i])
		}
	}

	return res, nil
}

// --- Upload Tickets & Watermarks ---

type UploadTicketInfo struct {
	TicketID  int64  `json:"ticket_id"`
	UploadURL string `json:"upload_url"`
	ExpiresAt string `json:"expires_at"`
	MaxBytes  int64  `json:"max_bytes"`
}

func (s *Service) CreateUploadTicket(ctx context.Context, in StoreMediaInput) (*UploadTicketInfo, error) {
	if !ValidScopes[in.Scope] || !ValidMediaKinds[in.MediaKind] {
		return nil, fmt.Errorf("%w: invalid ticket scope or media_kind", ErrBadInput)
	}
	rawToken, err := security.RandomToken(s.Cfg.TokenPrefix("upl"), 32)
	if err != nil {
		return nil, err
	}
	tokenHash := security.HashToken(s.Cfg.SessionKey, rawToken)
	exp := time.Now().UTC().Add(uploadTicketTTL)
	maxBytes := s.Opts.MaxUploadBytes
	if maxBytes > 250<<20 {
		maxBytes = 250 << 20
	}
	var id int64
	err = s.Pool.QueryRow(ctx, `
		INSERT INTO upload_ticket (
			token_hash, auth_user_id, target_scope, box_id, location_id, disposition_id,
			media_kind, expected_filename, caption, transcript, visual_notes,
			external_source, external_id, external_url, max_bytes, expires_at
		)
		VALUES ($1, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		RETURNING id
	`,
		tokenHash, nullableUUID(in.AuthUserID), in.Scope, in.BoxID, in.LocationID, in.DispositionID,
		in.MediaKind, strings.TrimSpace(in.Filename), strings.TrimSpace(in.Caption),
		strings.TrimSpace(in.Transcript), strings.TrimSpace(in.VisualNotes),
		in.ExternalSource, in.ExternalID, in.ExternalURL, maxBytes, exp,
	).Scan(&id)
	if err != nil {
		return nil, err
	}
	return &UploadTicketInfo{
		TicketID:  id,
		UploadURL: s.Cfg.PublicOrigin + "/api/uploads/t/" + rawToken,
		ExpiresAt: formatTime(exp),
		MaxBytes:  maxBytes,
	}, nil
}

func (s *Service) GetIngestWatermark(ctx context.Context, sourceKey string) (map[string]any, error) {
	var cursor string
	var metaBytes []byte
	var updatedAt time.Time
	err := s.Pool.QueryRow(ctx, `SELECT cursor_value, metadata, updated_at FROM ingest_watermark WHERE source_key = $1`, sourceKey).
		Scan(&cursor, &metaBytes, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]any{"source_key": sourceKey, "cursor_value": nil, "metadata": map[string]any{}, "updated_at": nil}, nil
	}
	if err != nil {
		return nil, err
	}
	var meta map[string]any
	_ = json.Unmarshal(metaBytes, &meta)
	if meta == nil {
		meta = map[string]any{}
	}
	return map[string]any{
		"source_key":   sourceKey,
		"cursor_value": cursor,
		"metadata":     meta,
		"updated_at":   formatTime(updatedAt),
	}, nil
}

func (s *Service) SetIngestWatermark(ctx context.Context, sourceKey, cursorValue string, meta map[string]any) (map[string]any, error) {
	if meta == nil {
		meta = map[string]any{}
	}
	metaBytes, _ := json.Marshal(meta)
	var updatedAt time.Time
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO ingest_watermark (source_key, cursor_value, metadata, updated_at)
		VALUES ($1, $2, $3::jsonb, now())
		ON CONFLICT (source_key) DO UPDATE
		SET cursor_value = EXCLUDED.cursor_value, metadata = EXCLUDED.metadata, updated_at = now()
		RETURNING updated_at
	`, sourceKey, cursorValue, string(metaBytes)).Scan(&updatedAt)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"source_key":   sourceKey,
		"cursor_value": cursorValue,
		"metadata":     meta,
		"updated_at":   formatTime(updatedAt),
	}, nil
}
