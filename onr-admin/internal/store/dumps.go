package store

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type DumpSummary struct {
	Path     string
	FileName string
	ModTime  time.Time
	Size     int64

	Time      time.Time
	RequestID string
	Method    string
	URLPath   string
	ClientIP  string
	Provider  string

	Model  string
	Stream *bool

	ProxyStatus  int
	StreamError  string
	HasTruncated bool
}

type DumpListOptions struct {
	Dir   string
	Limit int
}

type DumpFindOptions struct {
	Dir       string
	RequestID string
}

// ListDumpSummaries scans opts.Dir for *.log dump files and returns up to opts.Limit summaries
// sorted newest-first. opts.Dir is TrimSpace'd; opts.Limit is clamped to [1, 2000] when non-positive
// (defaults to 200). Returns nil, nil when the directory does not exist.
func ListDumpSummaries(opts DumpListOptions) ([]DumpSummary, error) {
	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		return nil, errors.New("dump dir is empty")
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 2000 {
		limit = 2000
	}

	type fileItem struct {
		path string
		info fs.FileInfo
	}
	items := make([]fileItem, 0, limit)
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".log") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		items = append(items, fileItem{path: path, info: info})
		return nil
	}); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	sort.Slice(items, func(i, j int) bool {
		mi := items[i].info.ModTime()
		mj := items[j].info.ModTime()
		if !mi.Equal(mj) {
			return mi.After(mj) // newest first
		}
		return items[i].info.Name() > items[j].info.Name()
	})
	if len(items) > limit {
		items = items[:limit]
	}

	out := make([]DumpSummary, 0, len(items))
	for _, it := range items {
		sum, err := ParseDumpSummary(it.path, it.info)
		if err != nil {
			// Best-effort: still include file entry with basic stats.
			out = append(out, DumpSummary{
				Path:     it.path,
				FileName: it.info.Name(),
				ModTime:  it.info.ModTime(),
				Size:     it.info.Size(),
			})
			continue
		}
		out = append(out, sum)
	}
	return out, nil
}

// FindDumpByRequestID looks up the dump file for opts.RequestID in opts.Dir.
// First tries a fast path for safe request IDs (direct filename match), then falls back to
// a full directory walk. Returns (summary, true, nil) when found, (zero, false, nil) when not.
// opts.Dir and opts.RequestID are TrimSpace'd; both must be non-empty.
func FindDumpByRequestID(opts DumpFindOptions) (DumpSummary, bool, error) {
	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		return DumpSummary{}, false, errors.New("dump dir is empty")
	}
	rid := strings.TrimSpace(opts.RequestID)
	if rid == "" {
		return DumpSummary{}, false, errors.New("request_id is empty")
	}

	if isSafeDumpRequestIDPathPart(rid) {
		candidate := filepath.Join(dir, rid+".log")
		sum, found, err := parseDumpSummaryIfExists(candidate)
		if err != nil {
			return DumpSummary{}, false, err
		}
		if found {
			if strings.TrimSpace(sum.RequestID) == "" {
				sum.RequestID = rid
			}
			return sum, true, nil
		}
	}

	var matched DumpSummary
	found := false
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".log") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if sum, ok := parseDumpSummary(path, info); ok {
			if strings.TrimSpace(sum.RequestID) != rid {
				return nil
			}
			if !found || isDumpSummaryNewer(sum, matched) {
				matched = sum
				found = true
			}
		}
		return nil
	}); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DumpSummary{}, false, nil
		}
		return DumpSummary{}, false, err
	}
	return matched, found, nil
}

// parseDumpSummaryIfExists stats path and parses the dump summary when the file exists.
// Returns (zero, false, nil) when path does not exist or is a directory.
func parseDumpSummaryIfExists(path string) (DumpSummary, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DumpSummary{}, false, nil
		}
		return DumpSummary{}, false, err
	}
	if info.IsDir() {
		return DumpSummary{}, false, nil
	}
	if sum, ok := parseDumpSummary(path, info); ok {
		return sum, true, nil
	}
	return DumpSummary{
		Path:     path,
		FileName: info.Name(),
		ModTime:  info.ModTime(),
		Size:     info.Size(),
	}, true, nil
}

// parseDumpSummary is a best-effort wrapper around ParseDumpSummary that returns (zero, false)
// on error. path and info must be valid file references; info must be non-nil.
func parseDumpSummary(path string, info os.FileInfo) (DumpSummary, bool) {
	sum, err := ParseDumpSummary(path, info)
	if err != nil {
		return DumpSummary{}, false
	}
	return sum, true
}

// isSafeDumpRequestIDPathPart reports whether v is safe to use as a filename component:
// must be non-empty, not "." or "..", and must not contain "/" or "\".
// v is TrimSpace'd internally.
func isSafeDumpRequestIDPathPart(v string) bool {
	s := strings.TrimSpace(v)
	if s == "" || s == "." || s == ".." {
		return false
	}
	if strings.Contains(s, "/") || strings.Contains(s, "\\") {
		return false
	}
	return true
}

// isDumpSummaryNewer reports whether a is more recent than b by comparing ModTime;
// uses Path as a tiebreaker when timestamps are equal.
func isDumpSummaryNewer(a, b DumpSummary) bool {
	if !a.ModTime.Equal(b.ModTime) {
		return a.ModTime.After(b.ModTime)
	}
	return a.Path > b.Path
}

// ParseDumpSummary opens the dump file at path, populates base fields from info (may be nil),
// and parses the META / ORIGIN REQUEST / PROXY RESPONSE / STREAM sections.
// Falls back to ModTime for Time when the META section does not set it.
func ParseDumpSummary(path string, info fs.FileInfo) (DumpSummary, error) {
	sum := DumpSummary{
		Path:     path,
		FileName: filepath.Base(path),
	}
	if info != nil {
		sum.ModTime = info.ModTime()
		sum.Size = info.Size()
	}

	f, err := os.Open(path) // #nosec G304 -- admin tool reads user-provided dump dir.
	if err != nil {
		return DumpSummary{}, err
	}
	defer func() { _ = f.Close() }()

	if err := parseDumpSummaryFromReader(&sum, f); err != nil {
		return DumpSummary{}, err
	}
	if sum.Time.IsZero() {
		sum.Time = sum.ModTime
	}
	return sum, nil
}

// parseDumpSummaryFromReader scans r line-by-line and fills in sum's fields from the
// structured dump sections (META, ORIGIN REQUEST, PROXY RESPONSE, STREAM).
// Stops early once all core fields are populated. sum must be non-nil. r must be non-nil.
func parseDumpSummaryFromReader(sum *DumpSummary, r io.Reader) error {
	if sum == nil {
		return errors.New("nil summary")
	}

	br := bufio.NewReader(r)
	section := ""
	gotOrigin := false
	var originBuf strings.Builder
	originBytes := 0

	for {
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		t := strings.TrimSpace(trimmed)
		if strings.HasPrefix(t, "=== ") && strings.HasSuffix(t, " ===") {
			section = t
			if errors.Is(err, io.EOF) {
				break
			}
			continue
		}

		switch section {
		case "=== META ===":
			parseDumpMetaLine(sum, trimmed)
		case "=== ORIGIN REQUEST ===":
			// Content ends with an empty line (writeBlock always appends a blank line).
			if t == "" {
				gotOrigin = true
				parseDumpOrigin(sum, originBuf.String())
				originBuf.Reset()
				originBytes = 0
				break
			}
			// Avoid huge allocations: we only need a small prefix to extract model/stream.
			if originBytes < 256*1024 {
				originBuf.WriteString(trimmed)
				originBuf.WriteByte('\n')
				originBytes += len(trimmed) + 1
			}
		case "=== PROXY RESPONSE ===":
			if strings.HasPrefix(strings.ToLower(t), "status=") {
				v := strings.TrimSpace(strings.TrimPrefix(t, "status="))
				if n, xerr := strconv.Atoi(v); xerr == nil {
					sum.ProxyStatus = n
				}
			}
		case "=== STREAM ===":
			if strings.HasPrefix(strings.ToLower(t), "error=") {
				sum.StreamError = strings.TrimSpace(strings.TrimPrefix(trimmed, "error="))
			}
		default:
			if strings.EqualFold(t, "[truncated]") {
				sum.HasTruncated = true
			}
		}

		if errors.Is(err, io.EOF) {
			break
		}

		// Fast path: once we have core fields, we can stop scanning.
		if sum.RequestID != "" &&
			sum.Method != "" &&
			sum.URLPath != "" &&
			sum.Provider != "" &&
			gotOrigin &&
			sum.ProxyStatus != 0 {
			break
		}
	}

	// If the file ended while still in ORIGIN REQUEST, best-effort parse.
	if section == "=== ORIGIN REQUEST ===" && originBuf.Len() > 0 {
		parseDumpOrigin(sum, originBuf.String())
	}

	return nil
}

// parseDumpMetaLine parses a single META section line and updates sum.
// Handles time=, request_id=, method=, path=, client_ip= keys and
// "  Key: Value" header indented lines (specifically X-Onr-Provider).
// sum must be non-nil. line must be pre-stripped of trailing newlines.
func parseDumpMetaLine(sum *DumpSummary, line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return
	}

	if strings.HasPrefix(trimmed, "time=") {
		raw := strings.TrimSpace(strings.TrimPrefix(trimmed, "time="))
		if ts, err := time.Parse(time.RFC3339, raw); err == nil {
			sum.Time = ts
		}
		return
	}
	if strings.HasPrefix(trimmed, "request_id=") {
		sum.RequestID = strings.TrimSpace(strings.TrimPrefix(trimmed, "request_id="))
		return
	}
	if strings.HasPrefix(trimmed, "method=") {
		sum.Method = strings.TrimSpace(strings.TrimPrefix(trimmed, "method="))
		return
	}
	if strings.HasPrefix(trimmed, "path=") {
		sum.URLPath = strings.TrimSpace(strings.TrimPrefix(trimmed, "path="))
		return
	}
	if strings.HasPrefix(trimmed, "client_ip=") {
		sum.ClientIP = strings.TrimSpace(strings.TrimPrefix(trimmed, "client_ip="))
		return
	}

	// headers section lines: "  Key: Value"
	if strings.HasPrefix(line, "  ") {
		kv := strings.TrimSpace(strings.TrimPrefix(line, "  "))
		parts := strings.SplitN(kv, ":", 2)
		if len(parts) != 2 {
			return
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		if strings.EqualFold(key, "X-Onr-Provider") {
			sum.Provider = val
		}
		return
	}
}

// parseDumpOrigin attempts to JSON-decode raw as the origin request body and extracts
// the "model" and "stream" fields into sum. No-op when raw is empty or starts with
// "[binary body omitted]". sum must be non-nil.
func parseDumpOrigin(sum *DumpSummary, raw string) {
	body := strings.TrimSpace(raw)
	if body == "" {
		return
	}
	if strings.HasPrefix(body, "[binary body omitted]") {
		return
	}

	type req struct {
		Model  string `json:"model"`
		Stream *bool  `json:"stream"`
	}

	var v req
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return
	}
	if strings.TrimSpace(v.Model) != "" {
		sum.Model = strings.TrimSpace(v.Model)
	}
	if v.Stream != nil {
		sum.Stream = v.Stream
	}
}
