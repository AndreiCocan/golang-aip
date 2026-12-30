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
	"github.com/AndreiCocan/golang-aip/pagination"
)

func TestParseQueryAndAccessors(t *testing.T) {
	if _, err := ParseQuery(nil); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("ParseQuery(nil) = %v, want %v", err, ErrInvalidOption)
	}

	var nilQ *Query
	if s, ok, err := nilQ.String("a", "a"); s != "" || ok || err != nil {
		t.Fatalf("nilQ.String() = (%q, %v, %v)", s, ok, err)
	}
	if u := nilQ.Unknown(); u != nil {
		t.Fatalf("nilQ.Unknown() = %v, want nil", u)
	}
	if err := nilQ.CheckUnknown(); err != nil {
		t.Fatalf("nilQ.CheckUnknown() = %v, want nil", err)
	}

	var zeroQ Query
	if s, ok, err := zeroQ.String("a", "a"); s != "" || ok || err != nil {
		t.Fatalf("zeroQ.String() = (%q, %v, %v)", s, ok, err)
	}
	if n, ok, err := zeroQ.Int32("pageSize", "page_size"); n != 0 || ok || err != nil {
		t.Fatalf("zeroQ.Int32() = (%d, %v, %v)", n, ok, err)
	}
	if n, ok, err := zeroQ.Int64("bigCount", "big_count"); n != 0 || ok || err != nil {
		t.Fatalf("zeroQ.Int64() = (%d, %v, %v)", n, ok, err)
	}
	if b, ok, err := zeroQ.Bool("flag", "flag"); b || ok || err != nil {
		t.Fatalf("zeroQ.Bool() = (%v, %v, %v)", b, ok, err)
	}
	if m, ok, err := zeroQ.Mask("updateMask", "update_mask"); !m.IsOmitted() || ok || err != nil {
		t.Fatalf("zeroQ.Mask() = (%v, %v, %v)", m, ok, err)
	}
	if u := zeroQ.Unknown(); u != nil {
		t.Fatalf("zeroQ.Unknown() = %v, want nil", u)
	}
	if err := zeroQ.CheckUnknown(); err != nil {
		t.Fatalf("zeroQ.CheckUnknown() = %v, want nil", err)
	}

	emptyQ, err := ParseRawQuery("")
	if err != nil {
		t.Fatalf("ParseRawQuery(\"\") error = %v", err)
	}
	if s, ok, err := emptyQ.String("a", "a"); s != "" || ok || err != nil {
		t.Fatalf("emptyQ.String() = (%q, %v, %v)", s, ok, err)
	}
	if err := emptyQ.CheckUnknown(); err != nil {
		t.Fatalf("emptyQ.CheckUnknown() = %v, want nil", err)
	}

	allowed := []string{"allowed"}
	q, err := ParseRawQuery("pageSize=25&bigCount=9000000000&show_deleted=true&updateMask=title,author&extra=1&allowed=2",
		QueryOptions{AllowedParams: allowed},
	)
	if err != nil {
		t.Fatalf("ParseRawQuery() error = %v", err)
	}
	allowed[0] = "extra"

	if v, ok, err := q.Int32("pageSize", "page_size"); err != nil || !ok || v != 25 {
		t.Fatalf("Int32() = (%d, %v, %v), want (25, true, nil)", v, ok, err)
	}
	if v, ok, err := q.Int64("bigCount", "big_count"); err != nil || !ok || v != 9000000000 {
		t.Fatalf("Int64() = (%d, %v, %v)", v, ok, err)
	}
	if v, ok, err := q.Bool("showDeleted", "show_deleted"); err != nil || !ok || !v {
		t.Fatalf("Bool() = (%v, %v, %v)", v, ok, err)
	}
	if m, ok, err := q.Mask("updateMask", "update_mask"); err != nil || !ok || !m.Equal(fields.MustParse("title,author")) {
		t.Fatalf("Mask() = (%v, %v, %v)", m, ok, err)
	}
	if diff := cmp.Diff([]string{"extra"}, q.Unknown()); diff != "" {
		t.Errorf("Unknown() mismatch (-want +got):\n%s", diff)
	}
	if err := q.CheckUnknown(); !errors.Is(err, ErrUnknownQueryParam) {
		t.Fatalf("CheckUnknown() = %v, want %v", err, ErrUnknownQueryParam)
	}

	t.Run("error cases", func(t *testing.T) {
		cases := []struct {
			name    string
			raw     string
			opts    []QueryOptions
			check   func(*Query) error
			wantErr error
		}{
			{
				name:    "negative max query length",
				raw:     "a=1",
				opts:    []QueryOptions{{MaxLength: -1}},
				wantErr: ErrInvalidOption,
			},
			{
				name:    "invalid allowed param name",
				raw:     "a=1",
				opts:    []QueryOptions{{AllowedParams: []string{"bad name"}}},
				wantErr: ErrInvalidOption,
			},
			{
				name:    "invalid error domain",
				raw:     "a=1",
				opts:    []QueryOptions{{ErrorDomain: "bad domain"}},
				wantErr: ErrInvalidOption,
			},
			{
				name:    "invalid MaskParseOptions rejected eagerly",
				raw:     "",
				opts:    []QueryOptions{{MaskParseOptions: fields.ParseOptions{MaxDepth: -1}}},
				wantErr: ErrInvalidOption,
			},
			{
				name:    "multiple option structs rejected",
				raw:     "a=1",
				opts:    []QueryOptions{{}, {}},
				wantErr: ErrInvalidOption,
			},
			{
				name:    "query too long",
				raw:     strings.Repeat("a=1&", 10),
				opts:    []QueryOptions{{MaxLength: 10}},
				wantErr: ErrInvalidQuery,
			},
			{
				name:    "invalid UTF-8 raw",
				raw:     string([]byte{0xff}),
				wantErr: ErrInvalidUTF8,
			},
			{
				name:    "invalid UTF-8 decoded value",
				raw:     "a=%ff",
				wantErr: ErrInvalidUTF8,
			},
			{
				name:    "invalid UTF-8 decoded key",
				raw:     "%ff=1",
				wantErr: ErrInvalidUTF8,
			},
			{
				name:    "semicolon rejected",
				raw:     "a=1;b=2",
				wantErr: ErrInvalidQuery,
			},
			{
				name:    "empty key rejected",
				raw:     "=1",
				wantErr: ErrInvalidQuery,
			},
			{
				name:    "bad percent escape",
				raw:     "a=%ZZ",
				wantErr: ErrInvalidQuery,
			},
			{
				name:    "duplicate key",
				raw:     "a=1&a=2",
				wantErr: ErrDuplicateQueryParam,
			},
			{
				name: "conflicting camel and snake",
				raw:  "pageSize=1&page_size=2",
				check: func(q *Query) error {
					_, _, err := q.Int32("pageSize", "page_size")
					return err
				},
				wantErr: ErrDuplicateQueryParam,
			},
			{
				name: "invalid int32",
				raw:  "pageSize=999999999999",
				check: func(q *Query) error {
					_, _, err := q.Int32("pageSize", "page_size")
					return err
				},
				wantErr: ErrInvalidQueryParam,
			},
			{
				name: "invalid int64",
				raw:  "n=abc",
				check: func(q *Query) error {
					_, _, err := q.Int64("n", "n")
					return err
				},
				wantErr: ErrInvalidQueryParam,
			},
			{
				name: "invalid bool non-canonical",
				raw:  "flag=1",
				check: func(q *Query) error {
					_, _, err := q.Bool("flag", "flag")
					return err
				},
				wantErr: ErrInvalidQueryParam,
			},
			{
				name: "without snake case ignores snake param",
				raw:  "page_size=10",
				opts: []QueryOptions{{DisableSnakeCase: true}},
				check: func(q *Query) error {
					if _, ok, err := q.Int32("pageSize", "page_size"); err != nil || ok {
						return errors.New("expected absent")
					}
					return q.CheckUnknown()
				},
				wantErr: ErrUnknownQueryParam,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				q, err := ParseRawQuery(tc.raw, tc.opts...)
				if err == nil && tc.check != nil {
					err = tc.check(q)
				}
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("duplicate query param metadata consistency", func(t *testing.T) {
		_, dupErr := ParseRawQuery("a=1&a=2")
		stDup, ok := aipstatus.FromError(dupErr)
		if !ok || !errors.Is(dupErr, ErrDuplicateQueryParam) {
			t.Fatalf("duplicate key error = %v", dupErr)
		}
		if diff := cmp.Diff(map[string]string{"param": "a"}, stDup.ErrorInfo().Metadata); diff != "" {
			t.Errorf("duplicate key Metadata mismatch (-want +got):\n%s", diff)
		}

		qConflict, err := ParseRawQuery("pageSize=1&page_size=2")
		if err != nil {
			t.Fatalf("ParseRawQuery() error = %v", err)
		}
		_, _, conflictErr := qConflict.Int32("pageSize", "page_size")
		stConflict, ok := aipstatus.FromError(conflictErr)
		if !ok || !errors.Is(conflictErr, ErrDuplicateQueryParam) {
			t.Fatalf("conflict error = %v", conflictErr)
		}
		if diff := cmp.Diff(map[string]string{"param": "pageSize"}, stConflict.ErrorInfo().Metadata); diff != "" {
			t.Errorf("conflict Metadata mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestParseListAndGetQuery(t *testing.T) {
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/v1/books?pageSize=50&pageToken=tok1&skip=10&filter=rating%3E4&orderBy=title+desc&showDeleted=true&view=FULL&readMask=title,author",
		nil,
	)

	gotDefault, err := ParseListQuery(req)
	if err != nil {
		t.Fatalf("ParseListQuery(default) error = %v", err)
	}
	if !gotDefault.ReadMask.IsOmitted() {
		t.Fatalf("ReadMask = %q, want omitted when AllowLegacyReadMask is false", gotDefault.ReadMask)
	}
	wantPageReq := pagination.Request{PageSize: 50, PageToken: "tok1", Skip: 10}
	if gotDefault.PaginationRequest() != wantPageReq {
		t.Errorf("PaginationRequest() = %+v, want %+v", gotDefault.PaginationRequest(), wantPageReq)
	}
	if gotDefault.Filter != "rating>4" || gotDefault.OrderBy != "title desc" || !gotDefault.ShowDeleted || gotDefault.View != "FULL" {
		t.Errorf("unexpected ListQuery: %+v", gotDefault)
	}

	if _, err := ParseListQuery(req, QueryOptions{RejectUnknownParams: true}); !errors.Is(err, ErrUnknownQueryParam) {
		t.Fatalf("ParseListQuery(rejectUnknown without legacyReadMask) = %v, want %v", err, ErrUnknownQueryParam)
	}

	gotLegacy, err := ParseListQuery(req, QueryOptions{AllowLegacyReadMask: true, RejectUnknownParams: true})
	if err != nil {
		t.Fatalf("ParseListQuery(legacyReadMask) error = %v", err)
	}
	if !gotLegacy.ReadMask.Equal(fields.MustParse("title,author")) {
		t.Errorf("ReadMask = %q, want title,author", gotLegacy.ReadMask)
	}

	reqGet := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/books/1?view=BASIC&read_mask=title", nil)
	if _, err := ParseGetQuery(reqGet, QueryOptions{RejectUnknownParams: true}); !errors.Is(err, ErrUnknownQueryParam) {
		t.Fatalf("ParseGetQuery(rejectUnknown without legacy) = %v, want %v", err, ErrUnknownQueryParam)
	}
	gotGet, err := ParseGetQuery(reqGet, QueryOptions{AllowLegacyReadMask: true, RejectUnknownParams: true})
	if err != nil {
		t.Fatalf("ParseGetQuery(legacy) error = %v", err)
	}
	if gotGet.View != "BASIC" || !gotGet.ReadMask.Equal(fields.MustParse("title")) {
		t.Errorf("GetQuery = %+v", gotGet)
	}
}

func TestParseCreateUpdateDeleteQuery(t *testing.T) {
	t.Run("create query", func(t *testing.T) {
		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/books?bookId=les-miserables&request_id=req-1&validateOnly=true",
			nil,
		)
		if _, err := ParseCreateQuery(req, "bad_Id"); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("ParseCreateQuery(bad idParam) = %v, want %v", err, ErrInvalidOption)
		}
		if _, err := ParseCreateQuery(req, "book_id", QueryOptions{RejectUnknownParams: true}); !errors.Is(err, ErrUnknownQueryParam) {
			t.Fatalf("ParseCreateQuery(without AllowValidateOnly) = %v, want %v", err, ErrUnknownQueryParam)
		}
		got, err := ParseCreateQuery(req, "book_id", QueryOptions{AllowValidateOnly: true, RejectUnknownParams: true})
		if err != nil {
			t.Fatalf("ParseCreateQuery() error = %v", err)
		}
		want := CreateQuery{ResourceID: "les-miserables", RequestID: "req-1", ValidateOnly: true}
		if got != want {
			t.Errorf("CreateQuery = %+v, want %+v", got, want)
		}

		reqNoID := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/books?requestId=req-2", nil)
		gotNoID, err := ParseCreateQuery(reqNoID, "", QueryOptions{RejectUnknownParams: true})
		if err != nil || gotNoID.RequestID != "req-2" || gotNoID.ResourceID != "" {
			t.Fatalf("ParseCreateQuery(empty idParam) = (%+v, %v)", gotNoID, err)
		}
	})

	t.Run("update query distinguishes omitted vs empty vs wildcard mask", func(t *testing.T) {
		reqOmitted := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/v1/books/1?allowMissing=true", nil)
		gotOmitted, err := ParseUpdateQuery(reqOmitted, QueryOptions{RejectUnknownParams: true})
		if err != nil {
			t.Fatalf("ParseUpdateQuery(omitted) error = %v", err)
		}
		if !gotOmitted.UpdateMask.IsOmitted() || !gotOmitted.AllowMissing {
			t.Errorf("omitted UpdateQuery = %+v", gotOmitted)
		}

		reqEmpty := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/v1/books/1?updateMask=", nil)
		gotEmpty, err := ParseUpdateQuery(reqEmpty, QueryOptions{RejectUnknownParams: true})
		if err != nil {
			t.Fatalf("ParseUpdateQuery(empty) error = %v", err)
		}
		if !gotEmpty.UpdateMask.IsEmpty() || gotEmpty.UpdateMask.IsOmitted() {
			t.Errorf("empty UpdateMask: isEmpty=%v isOmitted=%v", gotEmpty.UpdateMask.IsEmpty(), gotEmpty.UpdateMask.IsOmitted())
		}

		reqWild := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/v1/books/1?update_mask=*&validate_only=false&requestId=r1", nil)
		gotWild, err := ParseUpdateQuery(reqWild, QueryOptions{AllowValidateOnly: true, RejectUnknownParams: true})
		if err != nil {
			t.Fatalf("ParseUpdateQuery(wildcard) error = %v", err)
		}
		if !gotWild.UpdateMask.IsWildcard() || gotWild.ValidateOnly || gotWild.RequestID != "r1" {
			t.Errorf("wildcard UpdateQuery = %+v", gotWild)
		}
	})

	t.Run("delete query", func(t *testing.T) {
		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodDelete,
			`/v1/books/1?etag=%22v1%22&force=true&allowMissing=true&requestId=r9&validateOnly=true`,
			nil,
		)
		if _, err := ParseDeleteQuery(req, QueryOptions{RejectUnknownParams: true}); !errors.Is(err, ErrUnknownQueryParam) {
			t.Fatalf("ParseDeleteQuery(without validateOnly) = %v, want %v", err, ErrUnknownQueryParam)
		}
		got, err := ParseDeleteQuery(req, QueryOptions{AllowValidateOnly: true, RejectUnknownParams: true})
		if err != nil {
			t.Fatalf("ParseDeleteQuery() error = %v", err)
		}
		want := DeleteQuery{
			ETag:         `"v1"`,
			Force:        true,
			AllowMissing: true,
			RequestID:    "r9",
			ValidateOnly: true,
		}
		if got != want {
			t.Errorf("DeleteQuery = %+v, want %+v", got, want)
		}
	})
}

func BenchmarkParseListQuery(b *testing.B) {
	req := httptest.NewRequestWithContext(
		b.Context(),
		http.MethodGet,
		"/v1/books?pageSize=50&pageToken=abc123&filter=rating%3E4&orderBy=title+desc&showDeleted=false&view=BASIC",
		nil,
	)

	b.ReportAllocs()
	for b.Loop() {
		if _, err := ParseListQuery(req); err != nil {
			b.Fatal(err)
		}
	}
}
