package documents

import (
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"sync"
)

const (
	// Bump when VerifyPDF behavior or its applicable limits change.
	pdfVerificationPolicyRevision  = "pdf-verification-v1"
	pdfVerificationCacheLimit      = 256
	pdfVerificationCacheableIssues = 128
)

type pdfVerificationCacheEntry struct {
	key    string
	report PDFReport
}

type pdfVerificationCache struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	order   *list.List
	limit   int
}

func newPDFVerificationCache(limit int) *pdfVerificationCache {
	return &pdfVerificationCache{
		entries: make(map[string]*list.Element),
		order:   list.New(),
		limit:   limit,
	}
}

func (c *pdfVerificationCache) get(key string) (PDFReport, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.entries[key]
	if !ok {
		return PDFReport{}, false
	}
	c.order.MoveToFront(element)
	return clonePDFReport(element.Value.(pdfVerificationCacheEntry).report), true
}

func (c *pdfVerificationCache) put(key string, report PDFReport) {
	if c.limit <= 0 || len(report.Issues) > pdfVerificationCacheableIssues {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if element, ok := c.entries[key]; ok {
		element.Value = pdfVerificationCacheEntry{key: key, report: clonePDFReport(report)}
		c.order.MoveToFront(element)
		return
	}
	element := c.order.PushFront(pdfVerificationCacheEntry{key: key, report: clonePDFReport(report)})
	c.entries[key] = element
	if c.order.Len() > c.limit {
		oldest := c.order.Back()
		delete(c.entries, oldest.Value.(pdfVerificationCacheEntry).key)
		c.order.Remove(oldest)
	}
}

func clonePDFReport(report PDFReport) PDFReport {
	report.Issues = append([]PDFIssue(nil), report.Issues...)
	return report
}

func pdfVerificationCacheKey(userID string, data []byte, expected []string, version InsertVersionParams, policyRevision string, maxBytes int) string {
	contentHash := sha256.Sum256(data)
	expectedHash := hashVerificationFields(expected)
	cssHash := sha256.Sum256([]byte(version.CSSSnapshot))
	rendererVersion := version.RendererVersion
	if rendererVersion == "" {
		rendererVersion = RendererVersion
	}

	h := sha256.New()
	for _, field := range []string{
		userID,
		version.ContentKind,
		hex.EncodeToString(contentHash[:]),
		hex.EncodeToString(expectedHash[:]),
		rendererVersion,
		version.StyleName,
		version.CSSFilePath,
		hex.EncodeToString(cssHash[:]),
		policyRevision,
		strconv.Itoa(maxBytes),
	} {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(field)))
		_, _ = h.Write(length[:])
		_, _ = h.Write([]byte(field))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func hashVerificationFields(fields []string) [32]byte {
	h := sha256.New()
	for _, field := range fields {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(field)))
		_, _ = h.Write(length[:])
		_, _ = h.Write([]byte(field))
	}
	var hash [32]byte
	copy(hash[:], h.Sum(nil))
	return hash
}

func (s *Store) cachedPDFVerification(key string) (PDFReport, bool) {
	if s.pdfVerificationCache == nil {
		return PDFReport{}, false
	}
	return s.pdfVerificationCache.get(key)
}

func (s *Store) cachePDFVerification(key string, report PDFReport) {
	if s.pdfVerificationCache != nil {
		s.pdfVerificationCache.put(key, report)
	}
}

func (s *Service) verifyPDFWithCache(userID string, data []byte, expected []string, version InsertVersionParams) (PDFReport, bool) {
	key := pdfVerificationCacheKey(userID, data, expected, version, pdfVerificationPolicyRevision, MaxVerifiedPDFBytes)
	if report, ok := s.Store.cachedPDFVerification(key); ok {
		return report, true
	}
	report := VerifyPDF(data, expected, MaxVerifiedPDFBytes)
	s.Store.cachePDFVerification(key, report)
	return report, false
}
