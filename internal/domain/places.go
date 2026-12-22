package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	nominatimURL       = "https://nominatim.openstreetmap.org/search"
	googlePlacesURL    = "https://places.googleapis.com/v1/places:searchText"
	placesUserAgent    = "Boxes/1.0 (self-hosted household inventory)"
)

func HaversineMiles(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 3958.7613
	p1, p2 := lat1*math.Pi/180, lat2*math.Pi/180
	dp := (lat2 - lat1) * math.Pi / 180
	dl := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	if a > 1 {
		a = 1
	}
	return 2 * r * math.Asin(math.Sqrt(a))
}

func SearchNearbyPlaces(ctx context.Context, query string, lat, lon *float64, limit int, googleAPIKey string) ([]PlaceMatch, error) {
	clean := strings.TrimSpace(query)
	if clean == "" {
		return []PlaceMatch{}, nil
	}
	if limit <= 0 || limit > 15 {
		limit = 8
	}
	if googleAPIKey != "" {
		if res, err := searchGooglePlaces(ctx, clean, googleAPIKey, lat, lon, limit); err == nil {
			return res, nil
		}
	}
	return searchNominatim(ctx, clean, lat, lon, limit)
}

func searchGooglePlaces(ctx context.Context, query, apiKey string, lat, lon *float64, limit int) ([]PlaceMatch, error) {
	body := map[string]any{
		"textQuery":      query,
		"maxResultCount": limit,
	}
	if lat != nil && lon != nil {
		body["locationBias"] = map[string]any{
			"circle": map[string]any{
				"center": map[string]float64{"latitude": *lat, "longitude": *lon},
				"radius": 40000.0,
			},
		}
	}
	rawBody, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googlePlacesURL, bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Goog-Api-Key", apiKey)
	req.Header.Set("X-Goog-FieldMask", "places.id,places.displayName,places.formattedAddress,places.nationalPhoneNumber,places.internationalPhoneNumber,places.websiteUri,places.location,places.regularOpeningHours.weekdayDescriptions")

	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("google places HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Places []struct {
			ID                       string `json:"id"`
			DisplayName              struct{ Text string `json:"text"` } `json:"displayName"`
			FormattedAddress         string `json:"formattedAddress"`
			NationalPhoneNumber      string `json:"nationalPhoneNumber"`
			InternationalPhoneNumber string `json:"internationalPhoneNumber"`
			WebsiteURI               string `json:"websiteUri"`
			Location                 struct {
				Latitude  *float64 `json:"latitude"`
				Longitude *float64 `json:"longitude"`
			} `json:"location"`
			RegularOpeningHours struct {
				WeekdayDescriptions []string `json:"weekdayDescriptions"`
			} `json:"regularOpeningHours"`
		} `json:"places"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	out := make([]PlaceMatch, 0, len(payload.Places))
	for _, p := range payload.Places {
		if p.Location.Latitude == nil || p.Location.Longitude == nil {
			continue
		}
		name := strings.TrimSpace(p.DisplayName.Text)
		if name == "" {
			name = query
		}
		phone := p.NationalPhoneNumber
		if phone == "" {
			phone = p.InternationalPhoneNumber
		}
		hours := ""
		if len(p.RegularOpeningHours.WeekdayDescriptions) > 0 {
			maxH := len(p.RegularOpeningHours.WeekdayDescriptions)
			if maxH > 3 {
				maxH = 3
			}
			hours = strings.Join(p.RegularOpeningHours.WeekdayDescriptions[:maxH], "; ")
		}
		var dist *float64
		if lat != nil && lon != nil {
			d := math.Round(HaversineMiles(*lat, *lon, *p.Location.Latitude, *p.Location.Longitude)*100) / 100
			dist = &d
		}
		out = append(out, PlaceMatch{
			PlaceID:       p.ID,
			Name:          name,
			Address:       p.FormattedAddress,
			Phone:         phone,
			Website:       p.WebsiteURI,
			Hours:         hours,
			Latitude:      *p.Location.Latitude,
			Longitude:     *p.Location.Longitude,
			DistanceMiles: dist,
			Source:        "google_places",
		})
	}
	sortPlacesByDistance(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

type nominatimRow struct {
	PlaceID     any               `json:"place_id"`
	OSMType     string            `json:"osm_type"`
	OSMID       any               `json:"osm_id"`
	Lat         string            `json:"lat"`
	Lon         string            `json:"lon"`
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name"`
	Address     map[string]string `json:"address"`
	ExtraTags   map[string]string `json:"extratags"`
}

func searchNominatim(ctx context.Context, query string, lat, lon *float64, limit int) ([]PlaceMatch, error) {
	client := &http.Client{Timeout: 12 * time.Second}
	fetch := func(bounded bool, delta float64) ([]nominatimRow, error) {
		q := url.Values{}
		q.Set("q", query)
		q.Set("format", "jsonv2")
		q.Set("addressdetails", "1")
		q.Set("extratags", "1")
		q.Set("namedetails", "1")
		lim := limit
		if lim < 10 {
			lim = 10
		}
		q.Set("limit", strconv.Itoa(lim))
		if lat != nil && lon != nil {
			q.Set("viewbox", fmt.Sprintf("%f,%f,%f,%f", *lon-delta, *lat+delta, *lon+delta, *lat-delta))
			if bounded {
				q.Set("bounded", "1")
			} else {
				q.Set("bounded", "0")
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, nominatimURL+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", placesUserAgent)
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("nominatim HTTP %d", resp.StatusCode)
		}
		var rows []nominatimRow
		if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
			return nil, err
		}
		return rows, nil
	}

	var rows []nominatimRow
	var err error
	if lat != nil && lon != nil {
		rows, err = fetch(true, 0.55)
		if err != nil {
			return nil, err
		}
		if len(rows) < 3 {
			if extra, err2 := fetch(false, 0.55); err2 == nil {
				seen := make(map[string]bool, len(rows))
				for _, r := range rows {
					seen[fmt.Sprint(r.PlaceID)] = true
				}
				for _, r := range extra {
					key := fmt.Sprint(r.PlaceID)
					if !seen[key] {
						rows = append(rows, r)
						seen[key] = true
					}
				}
			}
		}
	} else {
		rows, err = fetch(false, 0.55)
		if err != nil {
			return nil, err
		}
	}

	out := make([]PlaceMatch, 0, len(rows))
	for _, r := range rows {
		plat, err1 := strconv.ParseFloat(r.Lat, 64)
		plon, err2 := strconv.ParseFloat(r.Lon, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		addr := formatOSMAddress(r)
		name := strings.TrimSpace(r.Name)
		if name == "" {
			name, _, _ = strings.Cut(addr, ",")
		}
		phone := firstNonEmpty(r.ExtraTags["phone"], r.ExtraTags["contact:phone"])
		website := firstNonEmpty(r.ExtraTags["website"], r.ExtraTags["contact:website"])
		hours := strings.TrimSpace(r.ExtraTags["opening_hours"])
		var dist *float64
		if lat != nil && lon != nil {
			d := math.Round(HaversineMiles(*lat, *lon, plat, plon)*100) / 100
			dist = &d
		}
		osmID := r.OSMID
		if osmID == nil {
			osmID = r.PlaceID
		}
		out = append(out, PlaceMatch{
			PlaceID:       fmt.Sprintf("osm:%s:%v", r.OSMType, osmID),
			Name:          name,
			Address:       addr,
			Phone:         strings.TrimSpace(phone),
			Website:       strings.TrimSpace(website),
			Hours:         hours,
			Latitude:      plat,
			Longitude:     plon,
			DistanceMiles: dist,
			Source:        "openstreetmap",
		})
	}
	sortPlacesByDistance(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func formatOSMAddress(r nominatimRow) string {
	street := strings.TrimSpace(strings.TrimSpace(r.Address["house_number"]) + " " + strings.TrimSpace(r.Address["road"]))
	city := firstNonEmpty(r.Address["city"], r.Address["town"], r.Address["village"], r.Address["hamlet"])
	stateZip := strings.TrimSpace(strings.TrimSpace(r.Address["state"]) + " " + strings.TrimSpace(r.Address["postcode"]))
	var parts []string
	for _, p := range []string{street, city, stateZip} {
		if strings.TrimSpace(p) != "" {
			parts = append(parts, strings.TrimSpace(p))
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, ", ")
	}
	return strings.TrimSpace(r.DisplayName)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func sortPlacesByDistance(items []PlaceMatch) {
	sort.SliceStable(items, func(i, j int) bool {
		di, dj := 1e12, 1e12
		if items[i].DistanceMiles != nil {
			di = *items[i].DistanceMiles
		}
		if items[j].DistanceMiles != nil {
			dj = *items[j].DistanceMiles
		}
		return di < dj
	})
}
