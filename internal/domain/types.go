// Package domain implements Boxes inventory, storage locations, dispositions,
// chunked media uploads, ffmpeg processing, Gemini multimodal auto-analysis,
// and MCP tools/UI Apps on top of homelab-ops/platform.
package domain

import (
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/ai"
)

var (
	ValidBoxStatuses = map[string]bool{
		"unassigned": true,
		"packing":    true,
		"sealed":     true,
		"in_storage": true,
		"moved":      true,
		"unpacked":   true,
	}
	ValidDispositions = map[string]bool{
		"donated": true,
		"sold":    true,
		"trashed": true,
		"loose":   true,
		"with_us": true,
	}
	ValidScopes = map[string]bool{
		"box":         true,
		"location":    true,
		"disposition": true,
		"inbox":       true,
	}
	ValidMediaKinds = map[string]bool{
		"photo": true,
		"video": true,
		"audio": true,
	}
	DispositionDefaultLabels = map[string]string{
		"donated": "Donated items",
		"sold":    "Sold items",
		"trashed": "Trashed / recycled",
		"loose":   "Loose in storage",
		"with_us": "Kept with us",
	}
)

// Options holds Boxes-specific runtime settings beyond mwap pkg/config.
type Options struct {
	MaxUploadBytes     int64
	GooglePlacesAPIKey string
	GeminiAPIKey       string
	GeminiModel        string
	AIAutoAnalyze      bool
}

func (o Options) AIEnabled() bool {
	return ai.IsConfigured(o.GeminiAPIKey)
}

type StorageLocation struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	ParentID    *int64   `json:"parent_id"`
	Path        string   `json:"path"`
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
	BoxCount    int      `json:"box_count,omitempty"`
	PhotoCount  int      `json:"photo_count,omitempty"`
}

type LocationDetail struct {
	StorageLocation
	Boxes []LocationBoxRef `json:"boxes"`
	Media []MediaAsset     `json:"media"`
}

type LocationBoxRef struct {
	ID           int64  `json:"id"`
	BoxNumber    *int   `json:"box_number"`
	ShortCode    string `json:"short_code"`
	Title        string `json:"title"`
	Status       string `json:"status"`
	PositionHint string `json:"position_hint"`
}

type PlaceMatch struct {
	PlaceID       string   `json:"place_id"`
	Name          string   `json:"name"`
	Address       string   `json:"address"`
	Phone         string   `json:"phone"`
	Website       string   `json:"website"`
	Hours         string   `json:"hours"`
	Latitude      float64  `json:"latitude"`
	Longitude     float64  `json:"longitude"`
	DistanceMiles *float64 `json:"distance_miles"`
	Source        string   `json:"source"`
}

type Keyframe struct {
	ID           int64   `json:"id"`
	FrameIndex   int     `json:"frame_index"`
	TimestampSec float64 `json:"timestamp_sec"`
	VisualNotes  string  `json:"visual_notes"`
	ImageURL     string  `json:"image_url"`
	ThumbURL     string  `json:"thumb_url"`
}

type MediaBoxTag struct {
	ID            int64  `json:"id"`
	BoxID         int64  `json:"box_id"`
	BoxNumber     *int   `json:"box_number"`
	ShortCode     string `json:"short_code"`
	Title         string `json:"title"`
	PositionHint  string `json:"position_hint"`
	DetectedLabel string `json:"detected_label"`
}

type PendingBoxImport struct {
	SuggestedBoxNumber *int              `json:"suggested_box_number,omitempty"`
	SuggestedShortCode string            `json:"suggested_short_code,omitempty"`
	SuggestedTitle     string            `json:"suggested_title"`
	CategoryRoom       string            `json:"category_room"`
	LocationName       string            `json:"location_name"`
	PositionHint       string            `json:"position_hint"`
	IsFragile          bool              `json:"is_fragile"`
	IsPriority         bool              `json:"is_priority"`
	Notes              string            `json:"notes"`
	Items              []NewBoxItemInput `json:"items"`
}

type MediaAsset struct {
	ID              int64             `json:"id"`
	MediaKind       string            `json:"media_kind"`
	Scope           string            `json:"scope"`
	BoxID           *int64            `json:"box_id"`
	BoxNumber       *int              `json:"box_number,omitempty"`
	BoxShortCode    *string           `json:"box_short_code,omitempty"`
	BoxTitle        string            `json:"box_title,omitempty"`
	LocationID      *int64            `json:"location_id"`
	DispositionID   *int64            `json:"disposition_id"`
	StorageMode     string            `json:"storage_mode"`
	MIMEType        string            `json:"mime_type"`
	ByteSize        int64             `json:"byte_size"`
	DurationSec     *float64          `json:"duration_sec"`
	Width           *int              `json:"width"`
	Height          *int              `json:"height"`
	ExternalSource  *string           `json:"external_source"`
	ExternalID      *string           `json:"external_id"`
	ExternalURL     *string           `json:"external_url"`
	Caption         string            `json:"caption"`
	Transcript      string            `json:"transcript"`
	VisualNotes     string            `json:"visual_notes"`
	AIStatus        string            `json:"ai_status"`
	AISummary       string            `json:"ai_summary"`
	AIError         string            `json:"ai_error"`
	AIAnalyzedAt    *string           `json:"ai_analyzed_at"`
	AIPendingImport *PendingBoxImport `json:"ai_pending_import,omitempty"`
	CapturedAt      *string           `json:"captured_at"`
	CreatedAt       *string           `json:"created_at"`
	FileURL         *string           `json:"file_url"`
	MediumURL       *string           `json:"medium_url"`
	ThumbURL        *string           `json:"thumb_url"`
	Keyframes       []Keyframe        `json:"keyframes,omitempty"`
	BoxTags         []MediaBoxTag     `json:"box_tags,omitempty"`
}

type BoxSummary struct {
	ID           int64    `json:"id"`
	BoxNumber    *int     `json:"box_number"`
	ShortCode    string   `json:"short_code"`
	Title        string   `json:"title"`
	CategoryRoom string   `json:"category_room"`
	Status       string   `json:"status"`
	IsFragile    bool     `json:"is_fragile"`
	IsPriority   bool     `json:"is_priority"`
	LocationID   *int64   `json:"location_id"`
	LocationPath string   `json:"location_path"`
	PositionHint string   `json:"position_hint"`
	ItemCount    int      `json:"item_count,omitempty"`
	MediaCount   int      `json:"media_count,omitempty"`
	MatchedItems []string `json:"matched_items,omitempty"`
	ThumbURL     *string  `json:"thumb_url"`
	UpdatedAt    string   `json:"updated_at,omitempty"`
}

type BoxItem struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Quantity     int      `json:"quantity"`
	ColorDetails string   `json:"color_details"`
	Category     string   `json:"category"`
	Notes        string   `json:"notes"`
	Source       string   `json:"source"`
	Confidence   *float64 `json:"confidence"`
}

type SpottedLocationPhoto struct {
	TagID         int64      `json:"tag_id"`
	PositionHint  string     `json:"position_hint"`
	DetectedLabel string     `json:"detected_label"`
	LocationPath  string     `json:"location_path"`
	Media         MediaAsset `json:"media"`
}

type BoxDetail struct {
	BoxSummary
	Notes                   string                 `json:"notes"`
	CreatedAt               string                 `json:"created_at"`
	BoxURL                  string                 `json:"box_url,omitempty"`
	Items                   []BoxItem              `json:"items"`
	Media                   []MediaAsset           `json:"media"`
	SpottedInLocationPhotos []SpottedLocationPhoto `json:"spotted_in_location_photos"`
}

type DispositionItem struct {
	ID               int64        `json:"id"`
	Name             string       `json:"name"`
	Disposition      string       `json:"disposition"`
	LocationID       *int64       `json:"location_id"`
	LocationPath     string       `json:"location_path"`
	ColorDetails     string       `json:"color_details"`
	RecipientOrBuyer string       `json:"recipient_or_buyer"`
	PriceCents       *int         `json:"price_cents"`
	Notes            string       `json:"notes"`
	Source           string       `json:"source,omitempty"`
	OccurredAt       string       `json:"occurred_at"`
	ThumbURL         *string      `json:"thumb_url,omitempty"`
	Media            []MediaAsset `json:"media"`
}

type SearchResults struct {
	Query        string            `json:"query"`
	Boxes        []BoxSummary      `json:"boxes"`
	Dispositions []DispositionItem `json:"dispositions"`
	Media        []MediaAsset      `json:"media"`
}

type TagBatchItem struct {
	ID        int64  `json:"id"`
	BoxNumber *int   `json:"box_number"`
	ShortCode string `json:"short_code"`
	Status    string `json:"status"`
}

func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
