package media_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/tui/media"
)

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseImageRefsAndExtractTokens(t *testing.T) {
	refs := media.ParseImageRefs("[image: image/png shot.png 640x480]\nsee [image: image/png a1b2c3d4] and ![cat](pics/cat.jpg) ![web](https://example.com/a.png)")
	if len(refs) != 4 {
		t.Fatalf("refs count = %d, want 4: %+v", len(refs), refs)
	}
	if refs[0].Kind != "path" || refs[0].Value != "shot.png" || refs[0].Width != 640 || refs[0].Height != 480 {
		t.Fatalf("badge ref 0 wrong: %+v", refs[0])
	}
	if refs[1].Kind != "sha" || refs[1].Value != "a1b2c3d4" {
		t.Fatalf("sha ref wrong: %+v", refs[1])
	}
	if refs[2].Kind != "path" || refs[2].Value != "pics/cat.jpg" || refs[2].Label != "cat" {
		t.Fatalf("md path image wrong: %+v", refs[2])
	}
	if refs[3].Kind != "url" || refs[3].Value != "https://example.com/a.png" {
		t.Fatalf("md url image wrong: %+v", refs[3])
	}

	dir := t.TempDir()
	pngPath := filepath.Join(dir, "photo.png")
	_ = os.WriteFile(pngPath, makePNG(t, 8, 8), 0o600)
	txt, paths := media.ExtractImageTokens("describe @photo.png carefully and @notes.txt", dir)
	if len(paths) != 1 || paths[0] != pngPath || txt != "describe carefully and @notes.txt" {
		t.Fatalf("ExtractImageTokens = %q %v", txt, paths)
	}
}

func TestParseGlamourImageBadgeWithAdjacentURL(t *testing.T) {
	refs := media.ParseImageRefs("Look at this: [image: pic] /tmp/pics/demo.png")
	if len(refs) != 1 || refs[0].Value != "/tmp/pics/demo.png" || refs[0].Token != "[image: pic]" || refs[0].Label != "demo.png" {
		t.Fatalf("Glamour badge+adjacent URL parse = %+v", refs)
	}
}

func TestDecodeGuardsRejectHugeDimensionsAndBadBytes(t *testing.T) {
	good := makePNG(t, 12, 10)
	img, err := media.DecodeBytes(good)
	if err != nil || img.Bounds().Dx() != 12 || img.Bounds().Dy() != 10 {
		t.Fatalf("decode good PNG failed: %v", err)
	}
	// Patch IHDR dimensions to 100000x100000 with valid CRC -> must be rejected by pixel cap.
	bomb := make([]byte, len(good))
	copy(bomb, good)
	binary.BigEndian.PutUint32(bomb[16:20], 100000)
	binary.BigEndian.PutUint32(bomb[20:24], 100000)
	crc := crc32.ChecksumIEEE(bomb[12:29])
	binary.BigEndian.PutUint32(bomb[29:33], crc)
	if _, err := media.DecodeBytes(bomb); err == nil {
		t.Fatal("pixel bomb PNG was not rejected")
	}
	if _, err := media.DecodeBytes([]byte("definitely not an image")); err == nil {
		t.Fatal("garbage bytes accepted as image")
	}
}

func TestClipboardImageWithMockRunnerNeverTouchesRealClipboard(t *testing.T) {
	pngBytes := makePNG(t, 20, 20)
	// 1) macOS with pngpaste available.
	r := media.Runner{
		GOOS:     "darwin",
		LookPath: func(name string) (string, error) { return "/usr/local/bin/" + name, nil },
		Run: func(ctx context.Context, name string, args []string, stdin []byte) ([]byte, error) {
			if filepath.Base(name) != "pngpaste" {
				t.Fatalf("unexpected tool call %s", name)
			}
			return pngBytes, nil
		},
	}
	out, err := media.ReadImagePNGWith(context.Background(), r)
	if err != nil || len(out) == 0 {
		t.Fatalf("pngpaste read failed: %v", err)
	}

	// 2) macOS built-in JXA fallback (no pngpaste) -> writes PNG into passed path.
	r2 := r
	r2.LookPath = func(name string) (string, error) {
		if name == "pngpaste" {
			return "", os.ErrNotExist
		}
		return "/usr/bin/osascript", nil
	}
	r2.Run = func(ctx context.Context, name string, args []string, stdin []byte) ([]byte, error) {
		outPath := args[len(args)-1]
		if err := os.WriteFile(outPath, pngBytes, 0o600); err != nil {
			return nil, err
		}
		return []byte("OK\n"), nil
	}
	out2, err := media.ReadImagePNGWith(context.Background(), r2)
	if err != nil || !bytes.Equal(out2, pngBytes) {
		t.Fatalf("JXA read fallback failed: %v", err)
	}

	// 3) JXA reports clipboard has no image -> clean error.
	r3 := r2
	r3.Run = func(ctx context.Context, name string, args []string, stdin []byte) ([]byte, error) {
		return []byte("NONE\n"), nil
	}
	if _, err := media.ReadImagePNGWith(context.Background(), r3); err == nil {
		t.Fatal("expected error when clipboard has no image")
	}

	// 4) Write image via injected runner (linux wl-copy receives PNG on stdin).
	rw := media.Runner{
		GOOS:     "linux",
		LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
		Run: func(ctx context.Context, name string, args []string, stdin []byte) ([]byte, error) {
			if filepath.Base(name) != "wl-copy" || !bytes.Equal(stdin, pngBytes) {
				t.Fatalf("wl-copy args=%v stdin bytes=%d", args, len(stdin))
			}
			return nil, nil
		},
	}
	if err := media.WriteImagePNGWith(context.Background(), rw, pngBytes); err != nil {
		t.Fatalf("write image failed: %v", err)
	}
	if err := media.WriteImagePNGWith(context.Background(), rw, []byte("not image")); err == nil {
		t.Fatal("non-image bytes accepted for clipboard image write")
	}
}
