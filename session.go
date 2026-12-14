package getparty

import (
	"cmp"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vbauerster/mpb/v8/decor"
)

// Session represents download session state
type Session struct {
	location       string
	URL            string
	OutputName     string
	AcceptRanges   string
	ContentType    string
	ContentLength  int64
	Elapsed        time.Duration
	Headers        map[string]string
	Parts          []*Part
	ExplicitOutput bool
	restored       bool
}

func (s *Session) makeParts(n uint) error {
	if n == 0 {
		return ErrZeroParts
	}

	if !s.isResumable() {
		n = 1
	}

	fragment := s.ContentLength / int64(n)
	if n != 1 && fragment < minFragment {
		return ErrTooFragmented
	}

	parts := make([]*Part, 0, n)

	var offset int64
	for i := range n {
		p := &Part{
			Id:    i + 1,
			Start: offset,
			Stop:  offset + fragment - 1,
		}
		offset += p.len()
		parts = append(parts, p)
	}

	if offset != s.ContentLength {
		parts[n-1].Stop = s.ContentLength - 1
	}

	s.Parts = parts
	return nil
}

func (s *Session) loadState(name string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	return cmp.Or(json.NewDecoder(f).Decode(s), f.Close())
}

func (s *Session) dumpState(name string) error {
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	return cmp.Or(json.NewEncoder(f).Encode(s), f.Close())
}

func (s *Session) merge(progress *progress, logger *log.Logger) (err error) {
	defer func() {
		if err == nil {
			err = withStack(s.Parts[0].output.checkContentMismatch(s.ContentLength))
		}
	}()

	if len(s.Parts) == 1 {
		if !s.isResumable() {
			s.ContentLength = s.Parts[0].Written
		}
		return nil
	}

	if !s.isResumable() {
		panic(errors.New("attempt to merge on unresumable session"))
	}

	parts := make([]*outFile, len(s.Parts))

	for i, p := range s.Parts {
		err := p.output.checkContentMismatch(p.Written)
		if err != nil {
			return withStack(err)
		}
		parts[i] = p.output
	}

	bar, err := progress.addMergeBar(len(s.Parts))
	if err != nil {
		return withStack(err)
	}
	defer bar.Abort(false)

	return concat(logger, bar, parts)
}

func (s Session) isResumable() bool {
	return strings.EqualFold(s.AcceptRanges, "bytes") && s.ContentLength >= 0
}

func (s Session) totalWritten() int64 {
	var total int64
	for _, p := range s.Parts {
		total += p.Written
	}
	return total
}

func (s Session) uncompletedPartsCount() int {
	count := len(s.Parts)
	for _, p := range s.Parts {
		if p.isContentDownloaded() {
			count--
		}
	}
	return count
}

func (s Session) summary(output string, loggers [lEVELS]*log.Logger) {
	loggers[INFO].Printf("Length: %d (%.1f) [%s]", s.ContentLength, decor.SizeB1024(s.ContentLength), s.ContentType)
	switch {
	case s.isResumable():
		if tw := s.totalWritten(); tw != 0 {
			remaining := s.ContentLength - tw
			loggers[INFO].Printf("Remaining: %d (%.1f)", remaining, decor.SizeB1024(remaining))
		}
	default:
		message := "Session is not resumable"
		loggers[WARN].Println(message)
		loggers[DBUG].Println(message)
	}
	if output == "" {
		return
	}
	if filepath.IsAbs(output) {
		if pwd, err := os.Getwd(); err == nil {
			if rel, err := filepath.Rel(pwd, output); err == nil && len(rel) < len(output) {
				output = rel
			}
		}
	}
	loggers[INFO].Printf("Saving to: %q", output)
}
