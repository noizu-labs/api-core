// cursor.go — agent-context
// purpose: §1 (contract 0.3) signed cursor codec, filter hash, page params, Link header
// owns: Cursor, CursorCodec, CursorError, FilterHash, ParsePageParams, LinkHeader
// works-with:
//   - errors.go#Error — ParsePageParams returns *Error (request.malformed)
//   - render.go#WithLinkHeader — emits the Link header from LinkHeader
//
// invariants: token = "c1." + b64url(payload) + "." + b64url(HMAC-SHA256);
//
//	payload key order d,h,id,k,p; HMAC covers the transmitted text, never a
//	re-serialisation; signatures compared with hmac.Equal; keys >= 32 bytes
//
// refreshed: 2026-12-17 api-core-0.3.0-go
package apicore

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const (
	cursorPrefix      = "c1."
	cursorMaxTokenLen = 2048
	cursorMinKeyLen   = 32
)

// Cursor is the decoded payload of a version-1 cursor token. K holds the
// sort key: strings, integers, booleans and nil. Floats are not supported
// (stringify them). P is the pinned anchor id and is omitted when empty.
type Cursor struct {
	D  string `json:"d"`
	H  string `json:"h"`
	ID string `json:"id"`
	K  []any  `json:"k"`
	P  string `json:"p,omitempty"`
}

// Cursor directions.
const (
	CursorNext = "next"
	CursorPrev = "prev"
)

// CursorError is returned by CursorCodec.Decode. Code is
// "request.invalid_cursor" or "request.cursor_mismatch". Its text never
// carries the token.
type CursorError struct {
	Code string
}

func (e *CursorError) Error() string { return "apicore: " + e.Code }

// Problem returns the catalog problem for the error (status 400). The
// query parameter defaults to "after"; pass WithParameter to override.
func (e *CursorError) Problem(opts ...ProblemOption) Problem {
	all := append([]ProblemOption{WithParameter("after")}, opts...)
	p, err := NewProblem(e.Code, all...)
	if err != nil {
		return internalProblem()
	}
	return p
}

var errInvalidCursor = &CursorError{Code: "request.invalid_cursor"}

// CursorCodec mints and verifies cursor tokens. Keys()[0] signs; every key
// verifies (rotation).
type CursorCodec struct {
	keys [][]byte
}

// NewCursorCodec builds a codec. keys[0] signs and every key verifies. It
// rejects an empty key list and any key shorter than 32 bytes.
func NewCursorCodec(keys ...[]byte) (*CursorCodec, error) {
	if len(keys) == 0 {
		return nil, fmt.Errorf("apicore: cursor codec needs at least one key")
	}
	out := make([][]byte, len(keys))
	for i, k := range keys {
		if len(k) < cursorMinKeyLen {
			return nil, fmt.Errorf("apicore: cursor key %d is %d bytes; need at least %d", i, len(k), cursorMinKeyLen)
		}
		out[i] = append([]byte(nil), k...)
	}
	return &CursorCodec{keys: out}, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func sign(key []byte, body string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(body))
	return b64(m.Sum(nil))
}

// jsonCompact marshals v without HTML escaping or a trailing newline, and
// leaves U+2028/U+2029 raw (encoding/json always escapes them; the other
// languages do not), so tokens match byte for byte.
func jsonCompact(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := bytes.TrimRight(buf.Bytes(), "\n")
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '\\' && i+1 < len(b) {
			if b[i+1] == 'u' && i+5 < len(b) && b[i+2] == '2' && b[i+3] == '0' && b[i+4] == '2' && (b[i+5] == '8' || b[i+5] == '9') {
				if b[i+5] == '8' {
					out = append(out, " "...)
				} else {
					out = append(out, " "...)
				}
				i += 5
				continue
			}
			out = append(out, b[i], b[i+1])
			i++
			continue
		}
		out = append(out, b[i])
	}
	return out, nil
}

// Encode mints a token for c. D must be "next" or "prev"; K entries must be
// string, bool, nil or an integer type.
func (cc *CursorCodec) Encode(c Cursor) (string, error) {
	if c.D != CursorNext && c.D != CursorPrev {
		return "", fmt.Errorf("apicore: cursor direction must be %q or %q", CursorNext, CursorPrev)
	}
	if c.K == nil {
		c.K = []any{}
	}
	for i, v := range c.K {
		switch v.(type) {
		case nil, string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		default:
			return "", fmt.Errorf("apicore: cursor sort key %d has unsupported type %T (strings, integers, booleans, nil only)", i, v)
		}
	}
	payload, err := jsonCompact(c)
	if err != nil {
		return "", fmt.Errorf("apicore: encode cursor: %w", err)
	}
	body := cursorPrefix + b64(payload)
	return body + "." + sign(cc.keys[0], body), nil
}

// DecodeOption customizes CursorCodec.Decode.
type DecodeOption func(*decodeOptions)

type decodeOptions struct{ expectedHash *string }

// WithExpectedHash makes Decode fail with request.cursor_mismatch when the
// token's filter hash differs.
func WithExpectedHash(h string) DecodeOption {
	return func(o *decodeOptions) { o.expectedHash = &h }
}

// Decode verifies and parses a token (contract section 1.2). Failures are
// *CursorError values.
func (cc *CursorCodec) Decode(token string, opts ...DecodeOption) (Cursor, error) {
	o := &decodeOptions{}
	for _, opt := range opts {
		opt(o)
	}
	if len(token) > cursorMaxTokenLen || !strings.HasPrefix(token, cursorPrefix) {
		return Cursor{}, errInvalidCursor
	}
	parts := strings.Split(token[len(cursorPrefix):], ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Cursor{}, errInvalidCursor
	}
	body := cursorPrefix + parts[0]
	ok := false
	for _, k := range cc.keys {
		// Evaluate every key: no early exit on the first match.
		if hmac.Equal([]byte(sign(k, body)), []byte(parts[1])) {
			ok = true
		}
	}
	if !ok {
		return Cursor{}, errInvalidCursor
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	if err != nil {
		return Cursor{}, errInvalidCursor
	}
	c, ok := parseCursorPayload(raw)
	if !ok {
		return Cursor{}, errInvalidCursor
	}
	if o.expectedHash != nil && *o.expectedHash != c.H {
		return Cursor{}, &CursorError{Code: "request.cursor_mismatch"}
	}
	return c, nil
}

func parseCursorPayload(raw []byte) (Cursor, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return Cursor{}, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return Cursor{}, false
	}
	var c Cursor
	d, ok := m["d"].(string)
	if !ok || (d != CursorNext && d != CursorPrev) {
		return Cursor{}, false
	}
	c.D = d
	if c.H, ok = m["h"].(string); !ok {
		return Cursor{}, false
	}
	if c.ID, ok = m["id"].(string); !ok {
		return Cursor{}, false
	}
	arr, ok := m["k"].([]any)
	if !ok {
		return Cursor{}, false
	}
	c.K = make([]any, len(arr))
	for i, v := range arr {
		switch t := v.(type) {
		case nil, string, bool:
			c.K[i] = t
		case json.Number:
			if n, err := t.Int64(); err == nil {
				c.K[i] = n
			} else if f, err := t.Float64(); err == nil {
				c.K[i] = f
			} else {
				return Cursor{}, false
			}
		default:
			return Cursor{}, false
		}
	}
	if pv, present := m["p"]; present {
		if c.P, ok = pv.(string); !ok {
			return Cursor{}, false
		}
	}
	return c, true
}

// filterExcluded are the pagination parameters dropped from the filter hash.
var filterExcluded = map[string]bool{
	"after": true, "before": true, "limit": true, "anchor": true,
	"anchor_mode": true, "anchor_side": true, "anchor_at": true, "include": true,
}

// FilterHash computes the 22-character filter hash of query parameters
// (contract section 1.3). url.Values is accepted as is.
func FilterHash(params map[string][]string) string {
	type pair struct{ k, v string }
	var pairs []pair
	for k, vs := range params {
		if filterExcluded[k] {
			continue
		}
		for _, v := range vs {
			pairs = append(pairs, pair{k, v})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].k != pairs[j].k {
			return pairs[i].k < pairs[j].k
		}
		return pairs[i].v < pairs[j].v
	})
	h := sha256.New()
	for _, p := range pairs {
		fmt.Fprintf(h, "%d:%s,%d:%s,", len(p.k), p.k, len(p.v), p.v)
	}
	return b64(h.Sum(nil)[:16])
}

// PageParams are the parsed cursor pagination query parameters.
type PageParams struct {
	Limit  int
	After  *string
	Before *string
}

// PageParamsOptions configures ParsePageParams. Zero values mean 20 and 100.
type PageParamsOptions struct {
	DefaultLimit int
	MaxLimit     int
}

// ParsePageParams reads limit, after and before (contract section 1.4). A
// bad limit, or after together with before, returns a *Error carrying a
// request.malformed problem.
func ParsePageParams(query url.Values, opts PageParamsOptions) (PageParams, error) {
	if opts.DefaultLimit <= 0 {
		opts.DefaultLimit = 20
	}
	if opts.MaxLimit <= 0 {
		opts.MaxLimit = 100
	}
	if opts.DefaultLimit > opts.MaxLimit {
		opts.DefaultLimit = opts.MaxLimit
	}
	out := PageParams{Limit: opts.DefaultLimit}
	if vs, ok := query["limit"]; ok && len(vs) > 0 {
		s := vs[0]
		if s == "" || strings.Trim(s, "0123456789") != "" {
			return PageParams{}, NewError("request.malformed", WithParameter("limit"),
				WithMessage("limit must be a positive integer"))
		}
		n, err := strconv.ParseUint(s, 10, 31) // 31 bits fits int everywhere; overflow clamps below
		switch {
		case err != nil: // digits only, so this is overflow: clamp
			out.Limit = opts.MaxLimit
		case n < 1:
			return PageParams{}, NewError("request.malformed", WithParameter("limit"),
				WithMessage("limit must be a positive integer"))
		case n > uint64(opts.MaxLimit):
			out.Limit = opts.MaxLimit
		default:
			out.Limit = int(n)
		}
	}
	after, hasAfter := query["after"]
	before, hasBefore := query["before"]
	if hasAfter && len(after) > 0 && hasBefore && len(before) > 0 {
		return PageParams{}, NewError("request.malformed", WithParameter("before"),
			WithMessage("after and before cannot be used together"))
	}
	if hasAfter && len(after) > 0 {
		v := after[0]
		out.After = &v
	}
	if hasBefore && len(before) > 0 {
		v := before[0]
		out.Before = &v
	}
	return out, nil
}

// LinkHeader builds the RFC 8288 Link value for the page's next and prev
// cursors (contract section 1.5). baseURL's existing query is kept except
// after, before and limit. It returns "" when neither cursor exists.
func LinkHeader(baseURL string, p *Page) string {
	if p == nil {
		return ""
	}
	var links []string
	if p.Next != nil && *p.Next != "" {
		links = append(links, `<`+linkURL(baseURL, "after", *p.Next, p.Limit)+`>; rel="next"`)
	}
	if p.Prev != nil && *p.Prev != "" {
		links = append(links, `<`+linkURL(baseURL, "before", *p.Prev, p.Limit)+`>; rel="prev"`)
	}
	return strings.Join(links, ", ")
}

func linkURL(base, key, cursor string, limit int) string {
	frag := ""
	if i := strings.IndexByte(base, '#'); i >= 0 {
		base, frag = base[:i], base[i:]
	}
	path, query := base, ""
	if i := strings.IndexByte(base, '?'); i >= 0 {
		path, query = base[:i], base[i+1:]
	}
	var kept []string
	for _, part := range strings.Split(query, "&") {
		if part == "" {
			continue
		}
		name := part
		if i := strings.IndexByte(part, '='); i >= 0 {
			name = part[:i]
		}
		if n, err := url.QueryUnescape(name); err == nil {
			name = n
		}
		if name == "after" || name == "before" || name == "limit" {
			continue
		}
		kept = append(kept, part)
	}
	kept = append(kept, key+"="+url.QueryEscape(cursor), "limit="+strconv.Itoa(limit))
	return path + "?" + strings.Join(kept, "&") + frag
}
