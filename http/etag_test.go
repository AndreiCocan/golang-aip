package aiphttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/etag"
)

func TestWriteETagAndNotModified(t *testing.T) {
	tag := etag.MustNewStrong("v1")

	WriteETag(nil, tag)
	WriteNotModified(nil, tag)

	rec := httptest.NewRecorder()
	WriteETag(rec, etag.ETag{})
	if got := rec.Header().Get(HeaderETag); got != "" {
		t.Fatalf("WriteETag(zero) set ETag = %q", got)
	}

	WriteETag(rec, tag)
	if got := rec.Header().Get(HeaderETag); got != `"v1"` {
		t.Fatalf("WriteETag() = %q, want %q", got, `"v1"`)
	}

	rec304 := httptest.NewRecorder()
	WriteNotModified(rec304, tag)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want %d", rec304.Code, http.StatusNotModified)
	}
	if got := rec304.Header().Get(HeaderETag); got != `"v1"` {
		t.Fatalf("ETag = %q, want %q", got, `"v1"`)
	}
	if rec304.Body.Len() != 0 {
		t.Fatalf("expected empty body on 304, got %q", rec304.Body.String())
	}
}

func TestParseETagHeader(t *testing.T) {
	tests := []struct {
		name    string
		nilHdr  bool
		values  []string
		opts    []ETagHeaderOptions
		want    etag.ETag
		wantErr error
	}{
		{
			name:   "nil header",
			nilHdr: true,
			want:   etag.ETag{},
		},
		{
			name: "absent header",
			want: etag.ETag{},
		},
		{
			name:   "strong tag with OWS",
			values: []string{`  "abc"  `},
			want:   etag.MustNewStrong("abc"),
		},
		{
			name:   "weak tag",
			values: []string{`W/"abc"`},
			want:   etag.MustNewWeak("abc"),
		},
		{
			name:   "unquoted accepted via ParseOptions",
			values: []string{`abc`},
			opts:   []ETagHeaderOptions{{ParseOptions: etag.ParseOptions{AllowUnquoted: true}}},
			want:   etag.MustNewStrong("abc"),
		},
		{
			name:    "multiple ETag headers",
			values:  []string{`"a"`, `"b"`},
			wantErr: ErrMultipleETagHeaders,
		},
		{
			name:    "malformed ETag",
			values:  []string{`unquoted`},
			wantErr: etag.ErrInvalidETag,
		},
		{
			name:    "invalid option domain",
			values:  []string{`"a"`},
			opts:    []ETagHeaderOptions{{ErrorDomain: "bad domain"}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "invalid ParseOptions rejected eagerly even when absent",
			opts:    []ETagHeaderOptions{{ParseOptions: etag.ParseOptions{MaxLength: -1}}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "multiple option structs rejected",
			values:  []string{`"a"`},
			opts:    []ETagHeaderOptions{{}, {}},
			wantErr: ErrInvalidOption,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var h http.Header
			if !tt.nilHdr {
				h = make(http.Header)
				for _, v := range tt.values {
					h.Add(HeaderETag, v)
				}
			}
			got, err := ParseETagHeader(h, tt.opts...)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("ParseETagHeader() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseETagHeader() unexpected error = %v", err)
			}
			if got != tt.want {
				t.Errorf("ParseETagHeader() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseAndCheckIfMatch(t *testing.T) {
	strongV1 := etag.MustNewStrong("v1")
	weakV1 := etag.MustNewWeak("v1")

	if _, err := ParseIfMatch(nil); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("ParseIfMatch(nil) = %v, want %v", err, ErrInvalidOption)
	}
	if err := CheckIfMatch(nil, strongV1); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("CheckIfMatch(nil) = %v, want %v", err, ErrInvalidOption)
	}

	reqMulti := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/v1/books/1", nil)
	reqMulti.Header.Add(HeaderIfMatch, `"v0"`)
	reqMulti.Header.Add(HeaderIfMatch, `"v1"`)
	list, err := ParseIfMatch(reqMulti)
	if err != nil {
		t.Fatalf("ParseIfMatch() error = %v", err)
	}
	if list.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", list.Len())
	}
	if _, err := ParseIfMatch(reqMulti, ConditionalOptions{}, ConditionalOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("ParseIfMatch(multiple opts) = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := ParseIfMatch(reqMulti, ConditionalOptions{ListOptions: etag.ListOptions{MaxTags: -1}}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("ParseIfMatch(invalid ListOptions) = %v, want %v", err, ErrInvalidOption)
	}

	tests := []struct {
		name     string
		headers  []string
		current  etag.ETag
		opts     []IfMatchOptions
		wantErr  error
		wantCode aipstatus.Code
	}{
		{
			name:    "absent optional succeeds",
			current: strongV1,
		},
		{
			name:     "absent required fails",
			current:  strongV1,
			opts:     []IfMatchOptions{{Required: true}},
			wantErr:  etag.ErrMissingETag,
			wantCode: aipstatus.CodeInvalidArgument,
		},
		{
			name:    "strong match succeeds",
			headers: []string{`"v0", "v1"`},
			current: strongV1,
		},
		{
			name:     "weak header fails strong comparison by default",
			headers:  []string{`W/"v1"`},
			current:  strongV1,
			wantErr:  etag.ErrETagMismatch,
			wantCode: aipstatus.CodeAborted,
		},
		{
			name:    "weak header succeeds with WeakComparison",
			headers: []string{`W/"v1"`},
			current: weakV1,
			opts:    []IfMatchOptions{{WeakComparison: true}},
		},
		{
			name:    "wildcard matches non-zero current",
			headers: []string{`*`},
			current: strongV1,
		},
		{
			name:     "wildcard fails on zero current",
			headers:  []string{`*`},
			current:  etag.ETag{},
			wantErr:  etag.ErrETagMismatch,
			wantCode: aipstatus.CodeAborted,
		},
		{
			name:    "unquoted accepted via ListOptions",
			headers: []string{`v1`},
			current: strongV1,
			opts:    []IfMatchOptions{{ListOptions: etag.ListOptions{AllowUnquoted: true}}},
		},
		{
			name:     "malformed header fails",
			headers:  []string{`unquoted`},
			current:  strongV1,
			wantErr:  etag.ErrInvalidETag,
			wantCode: aipstatus.CodeInvalidArgument,
		},
		{
			name:    "invalid error domain option",
			headers: []string{`"v1"`},
			current: strongV1,
			opts:    []IfMatchOptions{{ErrorDomain: "invalid domain"}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "invalid ListOptions rejected eagerly",
			current: strongV1,
			opts:    []IfMatchOptions{{ListOptions: etag.ListOptions{MaxLength: -1}}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "multiple option structs rejected",
			headers: []string{`"v1"`},
			current: strongV1,
			opts:    []IfMatchOptions{{}, {}},
			wantErr: ErrInvalidOption,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/v1/books/1", nil)
			for _, h := range tt.headers {
				req.Header.Add(HeaderIfMatch, h)
			}
			err := CheckIfMatch(req, tt.current, tt.opts...)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("CheckIfMatch() error = %v, want %v", err, tt.wantErr)
				}
				if tt.wantCode.IsError() && aipstatus.CodeOf(err) != tt.wantCode {
					t.Errorf("CodeOf() = %v, want %v", aipstatus.CodeOf(err), tt.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckIfMatch() unexpected error = %v", err)
			}
		})
	}
}

func TestParseAndCheckIfNoneMatch(t *testing.T) {
	strongV1 := etag.MustNewStrong("v1")
	weakV1 := etag.MustNewWeak("v1")

	if _, err := ParseIfNoneMatch(nil); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("ParseIfNoneMatch(nil) = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := CheckIfNoneMatch(nil, strongV1); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("CheckIfNoneMatch(nil) = %v, want %v", err, ErrInvalidOption)
	}

	reqParsed := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books/1", nil)
	reqParsed.Header.Set(HeaderIfNoneMatch, `*`)
	list, err := ParseIfNoneMatch(reqParsed)
	if err != nil || !list.IsWildcard() {
		t.Fatalf("ParseIfNoneMatch(*) = (%v, %v)", list, err)
	}
	if _, err := ParseIfNoneMatch(reqParsed, ConditionalOptions{}, ConditionalOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("ParseIfNoneMatch(multiple opts) = %v, want %v", err, ErrInvalidOption)
	}

	tests := []struct {
		name      string
		headers   []string
		current   etag.ETag
		opts      []IfNoneMatchOptions
		wantMatch bool
		wantErr   error
	}{
		{
			name:      "absent header does not match",
			current:   strongV1,
			wantMatch: false,
		},
		{
			name:      "weak comparison matches by default",
			headers:   []string{`W/"v1"`},
			current:   strongV1,
			wantMatch: true,
		},
		{
			name:      "strong comparison rejects weak match",
			headers:   []string{`W/"v1"`},
			current:   strongV1,
			opts:      []IfNoneMatchOptions{{StrongComparison: true}},
			wantMatch: false,
		},
		{
			name:      "strong comparison matches strong tag",
			headers:   []string{`"v0"`, `"v1"`},
			current:   strongV1,
			opts:      []IfNoneMatchOptions{{StrongComparison: true}},
			wantMatch: true,
		},
		{
			name:      "wildcard matches existing resource",
			headers:   []string{`*`},
			current:   weakV1,
			wantMatch: true,
		},
		{
			name:      "wildcard does not match absent resource",
			headers:   []string{`*`},
			current:   etag.ETag{},
			wantMatch: false,
		},
		{
			name:    "invalid header returns error",
			headers: []string{`"unclosed`},
			current: strongV1,
			wantErr: etag.ErrInvalidETag,
		},
		{
			name:    "invalid domain option",
			headers: []string{`"v1"`},
			current: strongV1,
			opts:    []IfNoneMatchOptions{{ErrorDomain: "bad domain"}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "invalid ListOptions rejected eagerly",
			current: strongV1,
			opts:    []IfNoneMatchOptions{{ListOptions: etag.ListOptions{MaxLength: -1}}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "multiple option structs rejected",
			headers: []string{`"v1"`},
			current: strongV1,
			opts:    []IfNoneMatchOptions{{}, {}},
			wantErr: ErrInvalidOption,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books/1", nil)
			for _, h := range tt.headers {
				req.Header.Add(HeaderIfNoneMatch, h)
			}
			got, err := CheckIfNoneMatch(req, tt.current, tt.opts...)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("CheckIfNoneMatch() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckIfNoneMatch() unexpected error = %v", err)
			}
			if got != tt.wantMatch {
				t.Errorf("CheckIfNoneMatch() = %v, want %v", got, tt.wantMatch)
			}
		})
	}
}

func BenchmarkCheckIfMatch(b *testing.B) {
	current := etag.MustNewStrong("etag-v1234567890")
	req := httptest.NewRequestWithContext(b.Context(), http.MethodPatch, "/v1/books/1", nil)
	req.Header.Set(HeaderIfMatch, `"etag-old", "etag-v1234567890"`)

	b.ReportAllocs()
	for b.Loop() {
		if err := CheckIfMatch(req, current); err != nil {
			b.Fatal(err)
		}
	}
}
