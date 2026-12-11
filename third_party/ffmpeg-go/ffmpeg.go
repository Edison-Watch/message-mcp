// Package ffmpeg is a minimal stand-in for github.com/u2takey/ffmpeg-go.
//
// github.com/beeper/line uses that library for one call (a video thumbnail),
// but the real module drags in the AWS SDK (about 4 MB of binary) for features
// we never use. go.mod replaces it with this package, which implements the
// subset of the API that call needs by running the ffmpeg command directly.
package ffmpeg

import (
	"bytes"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

// Args are positional filter arguments, joined with ":".
type Args []string

// KwArgs become command-line options: {"q:v": 5} is "-q:v 5".
type KwArgs map[string]any

// Stream is one input, the filters applied to it, and its output.
type Stream struct {
	input     string
	inputArgs KwArgs
	filters   []string
	output    string
	outArgs   KwArgs
	overwrite bool
	silent    bool
}

// Input starts a stream from a file.
func Input(filename string, kwargs ...KwArgs) *Stream {
	return &Stream{input: filename, inputArgs: merge(kwargs)}
}

// Filter appends a video filter such as scale.
func (s *Stream) Filter(name string, args Args, kwargs ...KwArgs) *Stream {
	spec := name
	parts := append([]string{}, args...)
	for _, kv := range sortedPairs(merge(kwargs)) {
		parts = append(parts, kv[0]+"="+kv[1])
	}
	if len(parts) > 0 {
		spec += "=" + strings.Join(parts, ":")
	}
	s.filters = append(s.filters, spec)
	return s
}

// Output sets the output file and its options.
func (s *Stream) Output(filename string, kwargs ...KwArgs) *Stream {
	s.output, s.outArgs = filename, merge(kwargs)
	return s
}

// OverWriteOutput passes -y.
func (s *Stream) OverWriteOutput() *Stream { s.overwrite = true; return s }

// Silent hides ffmpeg's console output.
func (s *Stream) Silent(silent bool) *Stream { s.silent = silent; return s }

// GetArgs returns the ffmpeg arguments for the stream.
func (s *Stream) GetArgs() []string {
	var args []string
	for _, kv := range sortedPairs(s.inputArgs) {
		args = append(args, "-"+kv[0], kv[1])
	}
	args = append(args, "-i", s.input)
	if len(s.filters) > 0 {
		args = append(args, "-vf", strings.Join(s.filters, ","))
	}
	for _, kv := range sortedPairs(s.outArgs) {
		args = append(args, "-"+kv[0], kv[1])
	}
	args = append(args, s.output)
	if s.overwrite {
		args = append(args, "-y")
	}
	return args
}

// Run executes ffmpeg and waits for it.
func (s *Stream) Run() error {
	cmd := exec.Command("ffmpeg", s.GetArgs()...)
	var stderr bytes.Buffer
	if s.silent {
		cmd.Stderr = &stderr
	}
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			lines := strings.Split(msg, "\n")
			return fmt.Errorf("%w: %s", err, lines[len(lines)-1])
		}
		return err
	}
	return nil
}

func merge(kwargs []KwArgs) KwArgs {
	out := KwArgs{}
	for _, k := range kwargs {
		for key, v := range k {
			out[key] = v
		}
	}
	return out
}

func sortedPairs(k KwArgs) [][2]string {
	out := make([][2]string, 0, len(k))
	for key, v := range k {
		out = append(out, [2]string{key, fmt.Sprint(v)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}
