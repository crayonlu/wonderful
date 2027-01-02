package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Runner abstracts external process execution for clipboard helpers so unit
// tests never touch the real machine clipboard.
type Runner struct {
	GOOS     string
	LookPath func(file string) (string, error)
	Run      func(ctx context.Context, name string, args []string, stdin []byte) ([]byte, error)
}

// DefaultRunner returns a Runner backed by os/exec.
func DefaultRunner() Runner {
	return Runner{
		GOOS:     runtime.GOOS,
		LookPath: exec.LookPath,
		Run: func(ctx context.Context, name string, args []string, stdin []byte) ([]byte, error) {
			cmd := exec.CommandContext(ctx, name, args...)
			if stdin != nil {
				cmd.Stdin = bytes.NewReader(stdin)
			}
			var errBuf bytes.Buffer
			cmd.Stderr = &errBuf
			out, err := cmd.Output()
			if err != nil && errBuf.Len() > 0 {
				return out, fmt.Errorf("%w: %s", err, strings.TrimSpace(errBuf.String()))
			}
			return out, err
		},
	}
}

// ReadImagePNG reads an image from the system clipboard and returns PNG bytes.
// Returns an error when clipboard has no decodable image.
func ReadImagePNG(ctx context.Context) ([]byte, error) {
	return ReadImagePNGWith(ctx, DefaultRunner())
}

// ReadImagePNGWith is ReadImagePNG with an injectable command runner.
func ReadImagePNGWith(ctx context.Context, r Runner) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if r.LookPath == nil || r.Run == nil {
		return nil, errors.New("WF8124: clipboard runner not configured")
	}
	goos := r.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	checkImg := func(b []byte) bool {
		if len(b) == 0 {
			return false
		}
		_, _, err := image.DecodeConfig(bytes.NewReader(b))
		return err == nil
	}
	switch goos {
	case "darwin":
		if bin, err := r.LookPath("pngpaste"); err == nil {
			out, err := r.Run(ctx, bin, []string{"-"}, nil)
			if err == nil && checkImg(out) {
				return out, nil
			}
		}
		// Built-in macOS path: JXA AppKit NSPasteboard PNG (or TIFF -> PNG) -> temp file.
		tmp, err := os.CreateTemp("", "wf-clip-read-*.png")
		if err != nil {
			return nil, err
		}
		tmpPath := tmp.Name()
		_ = tmp.Close()
		defer os.Remove(tmpPath)
		bin, err := r.LookPath("osascript")
		if err != nil {
			return nil, errors.New("WF8124: no osascript or pngpaste for clipboard image read")
		}
		out, err := r.Run(ctx, bin, []string{"-l", "JavaScript", "-e", jxaReadImageScript, tmpPath}, nil)
		if err != nil {
			return nil, fmt.Errorf("WF8124: clipboard image read failed: %w", err)
		}
		if !strings.Contains(string(out), "OK") {
			return nil, errors.New("WF8124: clipboard does not contain an image")
		}
		data, err := os.ReadFile(tmpPath)
		if err != nil || !checkImg(data) {
			return nil, errors.New("WF8124: clipboard image could not be decoded")
		}
		return data, nil
	default:
		type candidate struct {
			name string
			args []string
		}
		cands := []candidate{
			{"wl-paste", []string{"--type", "image/png"}},
			{"xclip", []string{"-selection", "clipboard", "-t", "image/png", "-o"}},
		}
		for _, c := range cands {
			if bin, err := r.LookPath(c.name); err == nil {
				out, err := r.Run(ctx, bin, c.args, nil)
				if err == nil && checkImg(out) {
					return out, nil
				}
			}
		}
		return nil, errors.New("WF8124: clipboard does not contain an image (need wl-paste or xclip)")
	}
}

const jxaReadImageScript = `ObjC.import('AppKit');
const args = $.NSProcessInfo.processInfo.arguments;
const outPath = args[args.length - 1].js;
const pb = $.NSPasteboard.generalPasteboard;
let data = pb.dataForType('public.png');
if (!data || data.length === 0) {
  const tiff = pb.dataForType('public.tiff');
  if (tiff && tiff.length > 0) {
    const rep = $.NSBitmapImageRep.imageRepWithData(tiff);
    if (rep) data = rep.representationUsingTypeProperties($.NSBitmapImageFileTypePNG, $());
  }
}
if (data && data.length > 0 && data.writeToFileAtomically(outPath, true)) { 'OK'; } else { 'NONE'; }`

const jxaWriteImageScript = `ObjC.import('AppKit');
const args = $.NSProcessInfo.processInfo.arguments;
const inPath = args[args.length - 1].js;
const data = $.NSData.dataWithContentsOfFile(inPath);
if (!data) { 'FAIL'; } else {
  const pb = $.NSPasteboard.generalPasteboard;
  pb.clearContents;
  pb.setDataForType(data, 'public.png');
  'OK';
}`

// WriteImagePNG places PNG image bytes onto the system clipboard.
func WriteImagePNG(ctx context.Context, pngBytes []byte) error {
	return WriteImagePNGWith(ctx, DefaultRunner(), pngBytes)
}

// WriteImagePNGWith is WriteImagePNG with an injectable command runner.
func WriteImagePNGWith(ctx context.Context, r Runner, pngBytes []byte) error {
	if _, err := DecodeBytes(pngBytes); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if r.GOOS == "darwin" || r.GOOS == "" {
		bin, err := r.LookPath("osascript")
		if err != nil {
			return errors.New("WF8125: osascript unavailable to write image clipboard")
		}
		tmp, err := os.CreateTemp("", "wf-clip-write-*.png")
		if err != nil {
			return err
		}
		tmpPath := tmp.Name()
		defer os.Remove(tmpPath)
		if _, err := tmp.Write(pngBytes); err != nil {
			_ = tmp.Close()
			return err
		}
		_ = tmp.Close()
		out, err := r.Run(ctx, bin, []string{"-l", "JavaScript", "-e", jxaWriteImageScript, tmpPath}, nil)
		if err != nil || !strings.Contains(string(out), "OK") {
			return fmt.Errorf("WF8125: failed writing image to clipboard: %v", err)
		}
		return nil
	}
	if bin, err := r.LookPath("wl-copy"); err == nil {
		_, err := r.Run(ctx, bin, []string{"--type", "image/png"}, pngBytes)
		return err
	}
	if bin, err := r.LookPath("xclip"); err == nil {
		_, err := r.Run(ctx, bin, []string{"-selection", "clipboard", "-t", "image/png", "-i"}, pngBytes)
		return err
	}
	return errors.New("WF8125: no wl-copy or xclip to write image clipboard")
}

// ReadTextClipboard reads plain text from the system clipboard (fallback when
// user presses Alt+V on a text clipboard).
func ReadTextClipboard(ctx context.Context) (string, error) {
	r := DefaultRunner()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if r.GOOS == "darwin" {
		if bin, err := r.LookPath("pbpaste"); err == nil {
			out, err := r.Run(ctx, bin, nil, nil)
			return string(out), err
		}
	}
	for _, c := range []struct {
		name string
		args []string
	}{{"wl-paste", []string{"--no-newline"}}, {"xclip", []string{"-selection", "clipboard", "-o"}}, {"xsel", []string{"-b"}}} {
		if bin, err := r.LookPath(c.name); err == nil {
			out, err := r.Run(ctx, bin, c.args, nil)
			return string(out), err
		}
	}
	return "", errors.New("WF8126: no text clipboard utility available")
}
