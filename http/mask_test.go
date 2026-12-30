package aiphttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
)

func TestExtractFieldMask(t *testing.T) {
	if _, err := ExtractFieldMask(nil); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("ExtractFieldMask(nil) = %v, want %v", err, ErrInvalidOption)
	}

	tests := []struct {
		name    string
		target  string
		headers []string
		hdrName string
		opts    []FieldMaskOptions
		want    fields.Mask
		wantErr error
	}{
		{
			name:   "absent returns omitted",
			target: "/v1/books",
			want:   fields.Omitted(),
		},
		{
			name:   "query param present",
			target: "/v1/books?$fields=title,author.name",
			want:   fields.MustParse("title,author.name"),
		},
		{
			name:   "percent-encoded query key and value",
			target: "/v1/books?%24fields=title%2Cauthor.name",
			want:   fields.MustParse("title,author.name"),
		},
		{
			name:   "query param empty returns Empty",
			target: "/v1/books?$fields=",
			want:   fields.Empty(),
		},
		{
			name:    "header present",
			target:  "/v1/books",
			headers: []string{"  title,author.name  "},
			want:    fields.MustParse("title,author.name"),
		},
		{
			name:    "multiple headers joined",
			target:  "/v1/books",
			headers: []string{"title", "author.name"},
			want:    fields.MustParse("title,author.name"),
		},
		{
			name:    "empty header returns Empty",
			target:  "/v1/books",
			headers: []string{"   "},
			want:    fields.Empty(),
		},
		{
			name:    "conflict rejected by default",
			target:  "/v1/books?$fields=title",
			headers: []string{"author"},
			wantErr: ErrConflictingFieldMask,
		},
		{
			name:    "query precedence",
			target:  "/v1/books?$fields=title",
			headers: []string{"author"},
			opts:    []FieldMaskOptions{{Precedence: FieldMaskPrecedenceQuery}},
			want:    fields.MustParse("title"),
		},
		{
			name:    "header precedence",
			target:  "/v1/books?$fields=title",
			headers: []string{"author"},
			opts:    []FieldMaskOptions{{Precedence: FieldMaskPrecedenceHeader}},
			want:    fields.MustParse("author"),
		},
		{
			name:    "custom query param and disable header",
			target:  "/v1/books?fields=title",
			headers: []string{"author"},
			opts:    []FieldMaskOptions{{QueryParam: "fields", DisableHeader: true}},
			want:    fields.MustParse("title"),
		},
		{
			name:    "custom header and disable query",
			target:  "/v1/books?$fields=title",
			hdrName: "X-Custom-Mask",
			headers: []string{"author"},
			opts:    []FieldMaskOptions{{Header: "X-Custom-Mask", DisableQuery: true}},
			want:    fields.MustParse("author"),
		},
		{
			name:   "parse options forwarded",
			target: "/v1/books?$fields=authors.*.name",
			opts:   []FieldMaskOptions{{ParseOptions: fields.ParseOptions{AllowCollectionWildcards: true}}},
			want:   fields.MustParse("authors.*.name", fields.ParseOptions{AllowCollectionWildcards: true}),
		},
		{
			name:    "duplicate query param rejected",
			target:  "/v1/books?$fields=title&$fields=author",
			wantErr: ErrDuplicateQueryParam,
		},
		{
			name:    "semicolon in query rejected",
			target:  "/v1/books?$fields=title;author",
			wantErr: ErrInvalidQuery,
		},
		{
			name:    "invalid percent encoding rejected",
			target:  "/v1/books?$fields=%ZZ",
			wantErr: ErrInvalidQuery,
		},
		{
			name:    "invalid UTF-8 in query rejected",
			target:  "/v1/books?$fields=%ff",
			wantErr: ErrInvalidUTF8,
		},
		{
			name:    "invalid UTF-8 in header rejected",
			target:  "/v1/books",
			headers: []string{string([]byte{0xff})},
			wantErr: ErrInvalidUTF8,
		},
		{
			name:    "max length exceeded",
			target:  "/v1/books?$fields=" + strings.Repeat("a", 20),
			opts:    []FieldMaskOptions{{MaxLength: 10}},
			wantErr: ErrFieldMaskTooLong,
		},
		{
			name:    "multiple headers max length exceeded",
			target:  "/v1/books",
			headers: []string{"title", "author.name"},
			opts:    []FieldMaskOptions{{MaxLength: 10}},
			wantErr: ErrFieldMaskTooLong,
		},
		{
			name:    "invalid mask syntax",
			target:  "/v1/books?$fields=title..author",
			wantErr: fields.ErrInvalidSyntax,
		},
		{
			name:    "invalid precedence value",
			target:  "/v1/books",
			opts:    []FieldMaskOptions{{Precedence: FieldMaskPrecedence(99)}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "invalid query param option",
			target:  "/v1/books",
			opts:    []FieldMaskOptions{{QueryParam: "bad name"}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "invalid header option",
			target:  "/v1/books",
			opts:    []FieldMaskOptions{{Header: "Bad:Header"}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "negative max length option",
			target:  "/v1/books",
			opts:    []FieldMaskOptions{{MaxLength: -1}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "invalid error domain option",
			target:  "/v1/books",
			opts:    []FieldMaskOptions{{ErrorDomain: "bad domain"}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "invalid nested ParseOptions rejected eagerly",
			target:  "/v1/books",
			opts:    []FieldMaskOptions{{ParseOptions: fields.ParseOptions{MaxPaths: -1}}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "multiple option structs rejected",
			target:  "/v1/books",
			opts:    []FieldMaskOptions{{}, {}},
			wantErr: ErrInvalidOption,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.target, nil)
			hdrName := tt.hdrName
			if hdrName == "" {
				hdrName = HeaderFieldMask
			}
			for _, h := range tt.headers {
				req.Header.Add(hdrName, h)
			}
			got, err := ExtractFieldMask(req, tt.opts...)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("ExtractFieldMask() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ExtractFieldMask() unexpected error = %v", err)
			}
			if !got.Equal(tt.want) {
				t.Errorf("ExtractFieldMask() = %q (omitted=%v, empty=%v), want %q (omitted=%v, empty=%v)",
					got, got.IsOmitted(), got.IsEmpty(), tt.want, tt.want.IsOmitted(), tt.want.IsEmpty())
			}
		})
	}
	reqDup := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books?$fields=title&$fields=author", nil)
	_, dupErr := ExtractFieldMask(reqDup)
	stDup, ok := aipstatus.FromError(dupErr)
	if !ok || !errors.Is(dupErr, ErrDuplicateQueryParam) {
		t.Fatalf("ExtractFieldMask(dup) = %v, want %v", dupErr, ErrDuplicateQueryParam)
	}
	if diff := cmp.Diff(map[string]string{"param": QueryParamFieldMask}, stDup.ErrorInfo().Metadata); diff != "" {
		t.Errorf("ErrorInfo.Metadata mismatch (-want +got):\n%s", diff)
	}
}

func BenchmarkExtractFieldMask(b *testing.B) {
	req := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/v1/books?pageSize=50&$fields=name,title,author.given_name,author.family_name", nil)

	b.ReportAllocs()
	for b.Loop() {
		if _, err := ExtractFieldMask(req); err != nil {
			b.Fatal(err)
		}
	}
}
