package domain

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp"
)

const (
	MediumMaxDim             = 1280
	ThumbMaxDim              = 400
	MaxVideoKeyframes        = 10
	ArchivalVideoShrinkBytes = 40 * 1024 * 1024
)

type ProcessedPhoto struct {
	RelPath    string
	MediumPath string
	ThumbPath  string
	MIMEType   string
	ByteSize   int64
	Width      int
	Height     int
}

type ExtractedKeyframe struct {
	FrameIndex   int
	TimestampSec float64
	RelPath      string
	ThumbPath    string
}

type ProcessedVideo struct {
	RelPath     string
	MediumPath  *string
	ThumbPath   *string
	MIMEType    string
	ByteSize    int64
	DurationSec *float64
	Width       *int
	Height      *int
	Keyframes   []ExtractedKeyframe
}

type ProcessedAudio struct {
	RelPath     string
	MIMEType    string
	ByteSize    int64
	DurationSec *float64
}

type ContactSheetTile struct {
	Label string
	Path  string
}

// ProcessPhotoBytes decodes an image, applies JPEG EXIF orientation, and saves original + medium + thumb JPEGs.
func ProcessPhotoBytes(storage *MediaStorage, raw []byte, fallbackExt string) (*ProcessedPhoto, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty photo")
	}
	if err := storage.EnsureDirs(); err != nil {
		return nil, err
	}

	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid image: %w", err)
	}
	format = strings.ToLower(format)
	if format == "jpeg" {
		if orient := readJPEGExifOrientation(raw); orient > 1 && orient <= 8 {
			img = applyExifOrientation(img, orient)
		}
	}

	extMap := map[string]string{"jpeg": "jpg", "png": "png", "webp": "webp", "gif": "gif"}
	mimeMap := map[string]string{"jpeg": "image/jpeg", "png": "image/png", "webp": "image/webp", "gif": "image/gif"}
	ext := extMap[format]
	if ext == "" {
		ext = fallbackExt
		if ext == "" {
			ext = "jpg"
		}
	}
	mimeType := mimeMap[format]
	if mimeType == "" {
		mimeType = "image/jpeg"
	}

	origRel, err := storage.NewRelPath("originals", ext)
	if err != nil {
		return nil, err
	}
	origFull, err := storage.ResolveRel(origRel)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(origFull, raw, 0o640); err != nil {
		return nil, err
	}

	medRel, err := storage.NewRelPath("medium", "jpg")
	if err != nil {
		return nil, err
	}
	medFull, _ := storage.ResolveRel(medRel)
	if err := saveJPEGVariant(img, medFull, MediumMaxDim, 84); err != nil {
		return nil, err
	}

	thumbRel, err := storage.NewRelPath("thumbs", "jpg")
	if err != nil {
		return nil, err
	}
	thumbFull, _ := storage.ResolveRel(thumbRel)
	if err := saveJPEGVariant(img, thumbFull, ThumbMaxDim, 78); err != nil {
		return nil, err
	}

	b := img.Bounds()
	return &ProcessedPhoto{
		RelPath:    origRel,
		MediumPath: medRel,
		ThumbPath:  thumbRel,
		MIMEType:   mimeType,
		ByteSize:   int64(len(raw)),
		Width:      b.Dx(),
		Height:     b.Dy(),
	}, nil
}

// ProcessVideoFile stores a video into MEDIA_DIR (shrinking >40MB raw clips via ffmpeg) and extracts keyframes.
func ProcessVideoFile(ctx context.Context, storage *MediaStorage, srcPath, mimeType, ext string) (*ProcessedVideo, error) {
	if err := storage.EnsureDirs(); err != nil {
		return nil, err
	}
	info, err := os.Stat(srcPath)
	if err != nil {
		return nil, err
	}
	srcSize := info.Size()
	ffmpegBin, _ := exec.LookPath("ffmpeg")

	savedMIME := strings.TrimSpace(mimeType)
	if savedMIME == "" {
		savedMIME = "video/mp4"
	}

	var origRel, origFull string
	if ffmpegBin != "" && srcSize > ArchivalVideoShrinkBytes {
		if candRel, err := storage.NewRelPath("originals", "mp4"); err == nil {
			candFull, _ := storage.ResolveRel(candRel)
			if transcodeArchivalMP4(ctx, ffmpegBin, srcPath, candFull) {
				if st, err := os.Stat(candFull); err == nil && st.Size() > 0 && st.Size() < srcSize {
					origRel = candRel
					origFull = candFull
					savedMIME = "video/mp4"
				} else {
					storage.DeleteRel(&candRel)
				}
			} else {
				storage.DeleteRel(&candRel)
			}
		}
	}

	if origRel == "" {
		if ext == "" {
			ext = "mp4"
		}
		var err error
		origRel, err = storage.NewRelPath("originals", ext)
		if err != nil {
			return nil, err
		}
		origFull, err = storage.ResolveRel(origRel)
		if err != nil {
			return nil, err
		}
		if err := copyFile(srcPath, origFull); err != nil {
			return nil, err
		}
	}

	finalStat, err := os.Stat(origFull)
	if err != nil {
		return nil, err
	}

	duration, width, height := probeVideo(ctx, origFull)
	var mediumRelPtr, thumbRelPtr *string
	var keyframes []ExtractedKeyframe

	if ffmpegBin != "" {
		timestamps := []float64{0.5}
		if duration != nil && *duration > 1.5 {
			d := *duration
			count := int(math.Round(d / 3.0))
			if count < 4 {
				count = 4
			}
			if count > MaxVideoKeyframes {
				count = MaxVideoKeyframes
			}
			timestamps = make([]float64, 0, count)
			step := d / float64(count+1)
			for i := 1; i <= count; i++ {
				timestamps = append(timestamps, math.Round(step*float64(i)*100)/100)
			}
		}
		for idx, ts := range timestamps {
			kfRel, err := storage.NewRelPath("keyframes", "jpg")
			if err != nil {
				continue
			}
			kfFull, _ := storage.ResolveRel(kfRel)
			if !extractFrame(ctx, ffmpegBin, origFull, ts, kfFull) {
				storage.DeleteRel(&kfRel)
				continue
			}
			kfThumbRel, err := storage.NewRelPath("thumbs", "jpg")
			if err != nil {
				continue
			}
			kfThumbFull, _ := storage.ResolveRel(kfThumbRel)
			if kfBytes, err := os.ReadFile(kfFull); err == nil {
				if img, _, err := image.Decode(bytes.NewReader(kfBytes)); err == nil {
					_ = saveJPEGVariant(img, kfThumbFull, ThumbMaxDim, 78)
				}
			}
			keyframes = append(keyframes, ExtractedKeyframe{
				FrameIndex:   idx,
				TimestampSec: ts,
				RelPath:      kfRel,
				ThumbPath:    kfThumbRel,
			})
		}
		if len(keyframes) > 0 {
			m := keyframes[0].RelPath
			t := keyframes[0].ThumbPath
			mediumRelPtr = &m
			thumbRelPtr = &t
		}
	}

	return &ProcessedVideo{
		RelPath:     origRel,
		MediumPath:  mediumRelPtr,
		ThumbPath:   thumbRelPtr,
		MIMEType:    savedMIME,
		ByteSize:    finalStat.Size(),
		DurationSec: duration,
		Width:       width,
		Height:      height,
		Keyframes:   keyframes,
	}, nil
}

// NormalizeAudioMIME returns a clean canonical audio MIME type and safe file extension.
func NormalizeAudioMIME(rawMIME, filename string) (string, string) {
	c := strings.ToLower(strings.TrimSpace(rawMIME))
	if base, _, ok := strings.Cut(c, ";"); ok {
		c = strings.TrimSpace(base)
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")

	switch c {
	case "audio/webm":
		return "audio/webm", "webm"
	case "audio/mp4", "audio/m4a", "audio/x-m4a", "audio/mp4a-latm":
		return "audio/mp4", "m4a"
	case "audio/mpeg", "audio/mp3", "audio/x-mpeg":
		return "audio/mpeg", "mp3"
	case "audio/wav", "audio/x-wav", "audio/wave", "audio/vnd.wave":
		return "audio/wav", "wav"
	case "audio/ogg", "audio/opus", "audio/vorbis":
		return "audio/ogg", "ogg"
	case "audio/aac", "audio/x-aac":
		return "audio/aac", "aac"
	case "audio/flac", "audio/x-flac":
		return "audio/flac", "flac"
	case "audio/amr":
		return "audio/amr", "amr"
	case "audio/3gpp":
		return "audio/3gpp", "3gp"
	}

	switch ext {
	case "webm":
		return "audio/webm", "webm"
	case "m4a", "mp4":
		return "audio/mp4", "m4a"
	case "mp3":
		return "audio/mpeg", "mp3"
	case "wav":
		return "audio/wav", "wav"
	case "ogg", "oga", "opus":
		return "audio/ogg", "ogg"
	case "aac":
		return "audio/aac", "aac"
	case "flac":
		return "audio/flac", "flac"
	case "amr":
		return "audio/amr", "amr"
	case "3gp":
		return "audio/3gpp", "3gp"
	}

	if strings.HasPrefix(c, "audio/") {
		if ext == "" || len(ext) > 8 || !isAlnum(ext) {
			ext = "audio"
		}
		return c, ext
	}
	return "audio/webm", "webm"
}

// ProcessAudioFile stores an audio clip into MEDIA_DIR and probes its duration when ffprobe is available.
func ProcessAudioFile(ctx context.Context, storage *MediaStorage, srcPath, mimeType, filename string) (*ProcessedAudio, error) {
	if err := storage.EnsureDirs(); err != nil {
		return nil, err
	}
	st, err := os.Stat(srcPath)
	if err != nil {
		return nil, err
	}
	if st.Size() == 0 {
		return nil, errors.New("empty audio file")
	}

	cleanMIME, ext := NormalizeAudioMIME(mimeType, filename)
	origRel, err := storage.NewRelPath("originals", ext)
	if err != nil {
		return nil, err
	}
	origFull, err := storage.ResolveRel(origRel)
	if err != nil {
		return nil, err
	}
	if err := copyFile(srcPath, origFull); err != nil {
		return nil, err
	}
	finalStat, err := os.Stat(origFull)
	if err != nil {
		return nil, err
	}
	duration, _, _ := probeVideo(ctx, origFull)
	return &ProcessedAudio{
		RelPath:     origRel,
		MIMEType:    cleanMIME,
		ByteSize:    finalStat.Size(),
		DurationSec: duration,
	}, nil
}

// BuildContactSheet renders up to 9 labeled thumbnails into a single JPEG grid for AI visual scanning.
func BuildContactSheet(tiles []ContactSheetTile) ([]byte, error) {
	if len(tiles) == 0 {
		return nil, errors.New("no images provided for contact sheet")
	}
	if len(tiles) > 9 {
		tiles = tiles[:9]
	}
	const (
		cols     = 3
		tileW    = 360
		tileH    = 270
		labelH   = 28
		pad      = 10
	)
	rows := (len(tiles) + cols - 1) / cols
	sheetW := cols*tileW + (cols+1)*pad
	sheetH := rows*(tileH+labelH) + (rows+1)*pad

	canvas := image.NewRGBA(image.Rect(0, 0, sheetW, sheetH))
	bg := color.RGBA{R: 20, G: 22, B: 26, A: 255}
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)

	headerBg := color.RGBA{R: 35, G: 40, B: 48, A: 255}
	tileBg := color.RGBA{R: 45, G: 48, B: 54, A: 255}

	for i, tile := range tiles {
		r := i / cols
		c := i % cols
		x0 := pad + c*(tileW+pad)
		y0 := pad + r*(tileH+labelH+pad)

		draw.Draw(canvas, image.Rect(x0, y0, x0+tileW, y0+labelH), &image.Uniform{C: headerBg}, image.Point{}, draw.Src)
		draw.Draw(canvas, image.Rect(x0, y0+labelH, x0+tileW, y0+labelH+tileH), &image.Uniform{C: tileBg}, image.Point{}, draw.Src)

		label := tile.Label
		if len(label) > 48 {
			label = label[:48]
		}
		d := &font.Drawer{
			Dst:  canvas,
			Src:  image.White,
			Face: basicfont.Face7x13,
			Dot:  fixed.P(x0+8, y0+19),
		}
		d.DrawString(label)

		raw, err := os.ReadFile(tile.Path)
		if err != nil {
			continue
		}
		src, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			continue
		}
		resized := resizeFit(src, tileW, tileH)
		rb := resized.Bounds()
		ox := x0 + (tileW-rb.Dx())/2
		oy := y0 + labelH + (tileH-rb.Dy())/2
		draw.Draw(canvas, image.Rect(ox, oy, ox+rb.Dx(), oy+rb.Dy()), resized, rb.Min, draw.Src)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: 82}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func probeVideo(ctx context.Context, path string) (*float64, *int, *int) {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return nil, nil, nil
	}
	pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(pctx, ffprobe, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path)
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, nil
	}
	var parsed struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, nil, nil
	}
	var dur *float64
	if parsed.Format.Duration != "" {
		if v, err := strconv.ParseFloat(parsed.Format.Duration, 64); err == nil {
			dur = &v
		}
	}
	var w, h *int
	for _, st := range parsed.Streams {
		if st.CodecType == "video" {
			if st.Width > 0 {
				ww := st.Width
				w = &ww
			}
			if st.Height > 0 {
				hh := st.Height
				h = &hh
			}
			break
		}
	}
	return dur, w, h
}

func extractFrame(ctx context.Context, ffmpegBin, videoPath string, ts float64, outPath string) bool {
	if ts < 0 {
		ts = 0
	}
	_ = os.MkdirAll(filepath.Dir(outPath), 0o750)
	fctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		fctx, ffmpegBin, "-y",
		"-ss", fmt.Sprintf("%.2f", ts),
		"-i", videoPath,
		"-frames:v", "1",
		"-vf", fmt.Sprintf("scale='min(%d,iw)':-2", MediumMaxDim),
		"-q:v", "4",
		outPath,
	)
	if err := cmd.Run(); err != nil {
		return false
	}
	st, err := os.Stat(outPath)
	return err == nil && st.Size() > 0
}

func transcodeArchivalMP4(ctx context.Context, ffmpegBin, srcPath, dstPath string) bool {
	_ = os.MkdirAll(filepath.Dir(dstPath), 0o750)
	tctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(
		tctx, ffmpegBin, "-y",
		"-i", srcPath,
		"-vf", "scale='min(1280,iw)':-2",
		"-r", "30",
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "26",
		"-pix_fmt", "yuv420p",
		"-c:a", "aac",
		"-b:a", "96k",
		"-movflags", "+faststart",
		dstPath,
	)
	if err := cmd.Run(); err != nil {
		return false
	}
	st, err := os.Stat(dstPath)
	return err == nil && st.Size() > 0
}

func saveJPEGVariant(src image.Image, dstPath string, maxDim, quality int) error {
	resized := resizeFit(src, maxDim, maxDim)
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	return jpeg.Encode(f, resized, &jpeg.Options{Quality: quality})
}

func resizeFit(src image.Image, maxW, maxH int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return src
	}
	if sw <= maxW && sh <= maxH {
		return src
	}
	scale := math.Min(float64(maxW)/float64(sw), float64(maxH)/float64(sh))
	dw := int(math.Round(float64(sw) * scale))
	dh := int(math.Round(float64(sh) * scale))
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// readJPEGExifOrientation parses the EXIF Orientation tag (0x0112) from a JPEG APP1 segment.
func readJPEGExifOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	pos := 2
	for pos+4 < len(data) {
		if data[pos] != 0xFF {
			break
		}
		marker := data[pos+1]
		if marker == 0xDA || marker == 0xD9 {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[pos+2 : pos+4]))
		if segLen < 2 || pos+2+segLen > len(data) {
			break
		}
		if marker == 0xE1 && segLen >= 16 && string(data[pos+4:pos+10]) == "Exif\x00\x00" {
			tiff := data[pos+10 : pos+2+segLen]
			if len(tiff) < 8 {
				return 1
			}
			var bo binary.ByteOrder
			if string(tiff[0:2]) == "II" {
				bo = binary.LittleEndian
			} else if string(tiff[0:2]) == "MM" {
				bo = binary.BigEndian
			} else {
				return 1
			}
			ifdOffset := int(bo.Uint32(tiff[4:8]))
			if ifdOffset+2 > len(tiff) {
				return 1
			}
			count := int(bo.Uint16(tiff[ifdOffset : ifdOffset+2]))
			for i := 0; i < count; i++ {
				ent := ifdOffset + 2 + i*12
				if ent+12 > len(tiff) {
					break
				}
				tag := bo.Uint16(tiff[ent : ent+2])
				if tag == 0x0112 {
					return int(bo.Uint16(tiff[ent+8 : ent+10]))
				}
			}
			return 1
		}
		pos += 2 + segLen
	}
	return 1
}

func applyExifOrientation(src image.Image, orient int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	var dst *image.RGBA
	switch orient {
	case 2: // Flip H
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(w-1-x, y, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 3: // Rotate 180
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(w-1-x, h-1-y, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 4: // Flip V
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(x, h-1-y, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 5: // Transpose
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(y, x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 6: // Rotate 90 CW
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(h-1-y, x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 7: // Transverse
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(h-1-y, w-1-x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 8: // Rotate 270 CW
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(y, w-1-x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	default:
		return src
	}
	return dst
}
