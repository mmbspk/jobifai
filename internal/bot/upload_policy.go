package bot

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-rod/rod"
)

// Use the current destination control, including tighter per-field limits.
// Only consume unambiguous byte attributes. HTML maxlength is not a byte limit.
func setDocumentFile(input *rod.Element, path string) error {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%w: attachment unavailable", errAdaptiveDocumentReview)
	}
	var accept string
	for _, key := range []string{"accept", "data-max-size-bytes", "data-max-file-size-bytes"} {
		attr, err := input.Attribute(key)
		if err != nil {
			return fmt.Errorf("%w: cannot read upload requirements", errAdaptiveDocumentReview)
		}
		if attr == nil || strings.TrimSpace(*attr) == "" {
			continue
		}
		if key == "accept" {
			accept = *attr
			continue
		}
		limit, err := strconv.ParseInt(strings.TrimSpace(*attr), 10, 64)
		if err != nil || info.Size() > limit {
			return fmt.Errorf("%w: cannot satisfy attachment size limit", errAdaptiveDocumentReview)
		}
	}
	if info.Size() <= 0 || info.Size() > 10<<20 || !acceptsDocument(path, accept) {
		return fmt.Errorf("%w: selected file does not meet upload requirements", errAdaptiveDocumentReview)
	}
	return input.SetFiles([]string{path})
}

func acceptsDocument(path, accept string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	media := map[string]string{".pdf": "application/pdf", ".doc": "application/msword",
		".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}[ext]
	if media == "" {
		return false
	}
	if strings.TrimSpace(accept) == "" {
		return true
	}
	for _, item := range strings.Split(strings.ToLower(accept), ",") {
		switch strings.TrimSpace(item) {
		case ext, media, "*/*", "application/*":
			return true
		}
	}
	return false
}
