package ffmpeg

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The exact call github.com/beeper/line makes for video thumbnails.
func thumb(in, out string) *Stream {
	return Input(in).
		Filter("scale", Args{"384:384:force_original_aspect_ratio=decrease"}).
		Output(out, KwArgs{"vframes": 1, "q:v": 5}).
		OverWriteOutput().
		Silent(true)
}

func TestArgs(t *testing.T) {
	got := thumb("in.mp4", "out.jpg").GetArgs()
	want := []string{"-i", "in.mp4", "-vf", "scale=384:384:force_original_aspect_ratio=decrease",
		"-q:v", "5", "-vframes", "1", "out.jpg", "-y"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestRunMakesThumbnail(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg not installed; CI must install it so this test runs")
		}
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.mp4"), filepath.Join(dir, "out.jpg")
	if b, err := exec.Command("ffmpeg", "-f", "lavfi", "-i", "testsrc=size=1280x720:duration=1", "-y", in).CombinedOutput(); err != nil {
		t.Fatalf("make test video: %v %s", err, b)
	}
	if err := thumb(in, out).Run(); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(out); err != nil || st.Size() == 0 {
		t.Fatalf("no thumbnail: %v", err)
	}
	err := thumb(filepath.Join(dir, "missing.mp4"), out).Run()
	if err == nil || !strings.Contains(err.Error(), "No such file") {
		t.Fatalf("expected the cause in the error, got %v", err)
	}
}

func TestTailKeepsLastBytes(t *testing.T) {
	w := &tail{max: 8}
	for _, s := range []string{"abc", "defgh", "ij", "0123456789XY"} {
		if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	if got := w.String(); got != "456789XY" {
		t.Fatalf("got %q", got)
	}
	w = &tail{max: 8}
	w.Write([]byte("abcdef"))
	w.Write([]byte("ghij"))
	if got := w.String(); got != "cdefghij" {
		t.Fatalf("got %q", got)
	}
}
