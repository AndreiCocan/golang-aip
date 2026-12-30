package pagination

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func TestResolvePageSize(t *testing.T) {
	tests := []struct {
		name       string
		pageSize   int32
		cfg        []PagerConfig
		want       int32
		wantErr    error
		wantReason string
		wantField  string
	}{
		{
			name:     "zero uses default",
			pageSize: 0,
			want:     DefaultPageSize,
		},
		{
			name:     "valid within range",
			pageSize: 25,
			want:     25,
		},
		{
			name:     "above max clamped by default",
			pageSize: 5000,
			want:     DefaultMaxPageSize,
		},
		{
			name:     "custom default and max",
			pageSize: 0,
			cfg:      []PagerConfig{{DefaultPageSize: 10, MaxPageSize: 20}},
			want:     10,
		},
		{
			name:     "custom max clamps",
			pageSize: 50,
			cfg:      []PagerConfig{{DefaultPageSize: 10, MaxPageSize: 20}},
			want:     20,
		},
		{
			name:       "above max rejected without clamp",
			pageSize:   25,
			cfg:        []PagerConfig{{DefaultPageSize: 10, MaxPageSize: 20, DisableClamp: true, Field: "page_size"}},
			wantErr:    ErrPageSizeTooLarge,
			wantReason: ReasonPageSizeTooLarge,
			wantField:  "page_size",
		},
		{
			name:       "negative rejected",
			pageSize:   -1,
			cfg:        []PagerConfig{{Field: "page_size"}},
			wantErr:    ErrNegativePageSize,
			wantReason: ReasonNegativePageSize,
			wantField:  "page_size",
		},
		{
			name:     "multiple config structs",
			pageSize: 10,
			cfg:      []PagerConfig{{}, {}},
			wantErr:  ErrInvalidOption,
		},
		{
			name:     "default page size negative",
			pageSize: 10,
			cfg:      []PagerConfig{{DefaultPageSize: -1}},
			wantErr:  ErrInvalidOption,
		},
		{
			name:     "max page size negative",
			pageSize: 10,
			cfg:      []PagerConfig{{MaxPageSize: -5}},
			wantErr:  ErrInvalidOption,
		},
		{
			name:     "default greater than max",
			pageSize: 10,
			cfg:      []PagerConfig{{DefaultPageSize: 100, MaxPageSize: 50}},
			wantErr:  ErrInvalidOption,
		},
		{
			name:     "max smaller than default 50",
			pageSize: 10,
			cfg:      []PagerConfig{{MaxPageSize: 20}},
			wantErr:  ErrInvalidOption,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolvePageSize(tc.pageSize, tc.cfg...)
			if tc.wantErr != nil {
				if tc.wantReason != "" {
					assertInvalidArgError(t, err, tc.wantReason, tc.wantErr, tc.wantField)
					return
				}
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ResolvePageSize() error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolvePageSize() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("ResolvePageSize() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestNewPagerValidation(t *testing.T) {
	cipher := MustNewAESGCM(testKey(1, 32))
	tests := []struct {
		name    string
		cipher  Cipher
		cfg     []PagerConfig
		wantErr error
	}{
		{
			name:   "valid defaults",
			cipher: cipher,
		},
		{
			name:   "valid with skip and max skip",
			cipher: cipher,
			cfg: []PagerConfig{{
				AllowSkip:       true,
				MaxSkip:         500,
				DefaultPageSize: 20,
				MaxPageSize:     100,
				DisableExpiry:   true,
			}},
		},
		{
			name:    "multiple config structs",
			cipher:  cipher,
			cfg:     []PagerConfig{{}, {}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "MaxSkip without AllowSkip",
			cipher:  cipher,
			cfg:     []PagerConfig{{MaxSkip: 100}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "MaxSkip negative",
			cipher:  cipher,
			cfg:     []PagerConfig{{AllowSkip: true, MaxSkip: -10}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "DisableExpiry with TTL",
			cipher:  cipher,
			cfg:     []PagerConfig{{DisableExpiry: true, TTL: time.Hour}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "nil cipher",
			cipher:  nil,
			wantErr: ErrInvalidOption,
		},
		{
			name:    "default page size exceeds max",
			cipher:  cipher,
			cfg:     []PagerConfig{{DefaultPageSize: 200, MaxPageSize: 100}},
			wantErr: ErrInvalidOption,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewPager(tc.cipher, tc.cfg...)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("NewPager() error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewPager() unexpected error: %v", err)
			}
			if p.Codec() == nil {
				t.Fatal("Pager.Codec() returned nil")
			}
		})
	}
}

func TestMustNewPagerPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("MustNewPager(nil) did not panic")
		}
	}()
	_ = MustNewPager(nil)
}

func TestPagerParseDefaultFieldsAndOverride(t *testing.T) {
	p := MustNewPager(MustNewAESGCM(testKey(1, 32)), PagerConfig{
		DefaultPageSize: 10,
		MaxPageSize:     20,
		DisableClamp:    true,
		DisableExpiry:   true,
	})
	if p.DefaultPageSize() != 10 || p.MaxPageSize() != 20 {
		t.Fatalf("page sizes = (%d, %d), want (10, 20)", p.DefaultPageSize(), p.MaxPageSize())
	}

	fp := NewFingerprint("publishers/acme")
	res, err := p.Parse(Request{PageSize: 5}, TokenOptions{Fingerprint: fp})
	if err != nil {
		t.Fatalf("Parse() unexpected error: %v", err)
	}
	if !res.Fingerprint.Equal(fp) {
		t.Fatal("Resolved.Fingerprint was not populated from TokenOptions")
	}

	_, err = p.Parse(Request{PageSize: -1})
	assertInvalidArgError(t, err, ReasonNegativePageSize, ErrNegativePageSize, "page_size")

	_, err = p.Parse(Request{PageSize: 25})
	assertInvalidArgError(t, err, ReasonPageSizeTooLarge, ErrPageSizeTooLarge, "page_size")

	_, err = p.Parse(Request{PageToken: "bad-token"})
	assertInvalidArgError(t, err, ReasonInvalidToken, ErrInvalidToken, "page_token")

	_, err = p.Parse(Request{Skip: -1})
	assertInvalidArgError(t, err, ReasonNegativeSkip, ErrNegativeSkip, "skip")

	_, err = p.Parse(Request{Skip: 5})
	assertInvalidArgError(t, err, ReasonSkipNotAllowed, ErrSkipNotAllowed, "skip")

	_, err = p.Parse(Request{PageToken: "bad-token"}, TokenOptions{Field: "cursor", ErrorDomain: "example.com/list"})
	assertInvalidArgError(t, err, ReasonInvalidToken, ErrInvalidToken, "cursor")
	if st, ok := aipstatus.FromError(err); !ok || st.ErrorInfo().Domain != "example.com/list" {
		t.Fatalf("unexpected error domain: %v", err)
	}

	if _, err := p.Parse(Request{}, TokenOptions{}, TokenOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("Parse(>1 opts) error = %v, want ErrInvalidOption", err)
	}
}

func TestPagerEncodeNextAndBuildPage(t *testing.T) {
	p := MustNewPager(MustNewAESGCM(testKey(1, 32)), PagerConfig{
		DefaultPageSize: 2,
		MaxPageSize:     10,
		DisableExpiry:   true,
	})
	fpA := NewFingerprint("publishers/a")
	fpB := NewFingerprint("publishers/b")

	res, err := p.Parse(Request{PageSize: 2}, TokenOptions{Fingerprint: fpA})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	tok, err := p.EncodeNext(res, Cursor{Keys: []KeyValue{StringKey("k2")}})
	if err != nil {
		t.Fatalf("EncodeNext() error = %v", err)
	}
	res2, err := p.Parse(Request{PageSize: 2, PageToken: tok}, TokenOptions{Fingerprint: fpA})
	if err != nil {
		t.Fatalf("Parse(EncodeNext token) error = %v", err)
	}
	if got, _ := res2.Cursor.Keys[0].AsString(); got != "k2" {
		t.Fatalf("decoded key = %q, want k2", got)
	}

	tokOverride, err := p.EncodeNext(res, Cursor{Keys: []KeyValue{StringKey("k3")}}, TokenOptions{Fingerprint: fpB})
	if err != nil {
		t.Fatalf("EncodeNext(override) error = %v", err)
	}
	if _, err := p.Parse(Request{PageToken: tokOverride}, TokenOptions{Fingerprint: fpB}); err != nil {
		t.Fatalf("Parse(override token) error = %v", err)
	}
	if _, err := p.EncodeNext(res, Cursor{}, TokenOptions{}, TokenOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("EncodeNext(>1 opts) error = %v, want ErrInvalidOption", err)
	}

	cursorOf := func(s string) (Cursor, error) {
		kv, err := KeyFrom(s)
		if err != nil {
			return Cursor{}, err
		}
		return Cursor{Keys: []KeyValue{kv}}, nil
	}

	page1, err := BuildPage(p, res, []string{"a", "b", "c"}, cursorOf)
	if err != nil {
		t.Fatalf("BuildPage(hasMore) error = %v", err)
	}
	if diff := cmp.Diff([]string{"a", "b"}, page1.Items); diff != "" {
		t.Fatalf("BuildPage items mismatch (-want +got):\n%s", diff)
	}
	if page1.NextPageToken == "" {
		t.Fatal("BuildPage expected non-empty NextPageToken")
	}
	nextRes, err := p.Parse(Request{PageSize: 2, PageToken: page1.NextPageToken}, TokenOptions{Fingerprint: fpA})
	if err != nil {
		t.Fatalf("Parse(BuildPage token) error = %v", err)
	}
	if got, _ := nextRes.Cursor.Keys[0].AsString(); got != "b" {
		t.Fatalf("BuildPage cursor key = %q, want b", got)
	}

	pageLast, err := BuildPage(p, nextRes, []string{"c"}, cursorOf)
	if err != nil {
		t.Fatalf("BuildPage(last) error = %v", err)
	}
	if diff := cmp.Diff([]string{"c"}, pageLast.Items); diff != "" {
		t.Fatalf("BuildPage last items mismatch (-want +got):\n%s", diff)
	}
	if pageLast.NextPageToken != "" {
		t.Fatalf("BuildPage(last) NextPageToken = %q, want empty", pageLast.NextPageToken)
	}

	boom := errors.New("extract failed")
	if _, err := BuildPage(p, res, []string{"a", "b", "c"}, func(string) (Cursor, error) { return Cursor{}, boom }); !errors.Is(err, boom) {
		t.Fatalf("BuildPage(cursorOf err) = %v, want boom", err)
	}
	if _, err := BuildPage(p, res, []string{"a"}, nil); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("BuildPage(nil cursorOf) = %v, want ErrInvalidOption", err)
	}
	if _, err := BuildPage(p, Resolved{PageSize: 0}, []string{"a"}, cursorOf); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("BuildPage(PageSize:0) = %v, want ErrInvalidOption", err)
	}
	if _, err := BuildPage(p, res, []string{"a"}, cursorOf, TokenOptions{}, TokenOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("BuildPage(>1 opts) = %v, want ErrInvalidOption", err)
	}
}

func TestPagerSkipDegradedAndOverflow(t *testing.T) {
	cipher := MustNewAESGCM(testKey(1, 32))
	p := MustNewPager(cipher, PagerConfig{AllowSkip: true, MaxSkip: 100, DisableExpiry: true})

	tok, err := p.EncodeDegradedSkip(Cursor{Offset: 20}, 30)
	if err != nil {
		t.Fatalf("EncodeDegradedSkip() error = %v", err)
	}

	res, err := p.Parse(Request{PageSize: 10, PageToken: tok, Skip: 5})
	if err != nil {
		t.Fatalf("Parse() unexpected error: %v", err)
	}
	if !res.HasToken || res.PageSize != 10 || res.Skip != 35 || res.Cursor.Offset != 20 || res.Cursor.RemainingSkip != 30 {
		t.Fatalf("Parse() = %+v, want PageSize=10 Skip=35 Offset=20 RemainingSkip=30", res)
	}

	_, err = p.Parse(Request{PageToken: tok, Skip: 71})
	assertInvalidArgError(t, err, ReasonSkipTooLarge, ErrSkipTooLarge, "skip")

	if _, err := p.EncodeDegradedSkip(Cursor{}, 0); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("EncodeDegradedSkip(0) error = %v, want %v", err, ErrInvalidCursor)
	}
	if _, err := p.EncodeDegradedSkip(Cursor{}, 101); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("EncodeDegradedSkip(>maxSkip) error = %v, want %v", err, ErrInvalidCursor)
	}

	noSkipPager := MustNewPager(cipher, PagerConfig{DisableExpiry: true})
	if _, err := noSkipPager.EncodeDegradedSkip(Cursor{}, 5); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("EncodeDegradedSkip without AllowSkip error = %v, want %v", err, ErrInvalidOption)
	}
	_, err = noSkipPager.Parse(Request{PageToken: tok})
	assertInvalidArgError(t, err, ReasonSkipNotAllowed, ErrSkipNotAllowed, "skip")

	unlimitedSkip := MustNewPager(cipher, PagerConfig{AllowSkip: true, DisableExpiry: true})
	maxTok, err := unlimitedSkip.EncodeDegradedSkip(Cursor{}, math.MaxInt64-2)
	if err != nil {
		t.Fatalf("EncodeDegradedSkip(MaxInt64-2) error = %v", err)
	}
	_, err = unlimitedSkip.Parse(Request{PageToken: maxTok, Skip: 5})
	assertInvalidArgError(t, err, ReasonSkipTooLarge, ErrSkipTooLarge, "skip")
}

func TestTrimLookahead(t *testing.T) {
	items := []int{1, 2, 3, 4}

	trimmed, more := TrimLookahead(items, 3)
	if !more || cmp.Diff([]int{1, 2, 3}, trimmed) != "" {
		t.Fatalf("TrimLookahead(4, 3) = (%v, %v), want ([1 2 3], true)", trimmed, more)
	}
	if cap(trimmed) != 3 {
		t.Fatalf("cap(trimmed) = %d, want 3", cap(trimmed))
	}

	exact, more := TrimLookahead(items, 4)
	if more || cmp.Diff(items, exact) != "" {
		t.Fatalf("TrimLookahead(4, 4) = (%v, %v), want (%v, false)", exact, more, items)
	}

	none, more := TrimLookahead(items, 0)
	if more || none != nil {
		t.Fatalf("TrimLookahead(4, 0) = (%v, %v), want (nil, false)", none, more)
	}
}

func TestSlicePage(t *testing.T) {
	p := MustNewPager(MustNewAESGCM(testKey(1, 32)), PagerConfig{
		DefaultPageSize: 3,
		MaxPageSize:     10,
		AllowSkip:       true,
		DisableExpiry:   true,
	})
	items := []string{"a", "b", "c", "d", "e", "f", "g"}
	fp := NewFingerprint("books")

	var collected []string
	var token string
	pages := 0
	for {
		page, err := SlicePage(p, items, Request{PageSize: 3, PageToken: token}, TokenOptions{Fingerprint: fp})
		if err != nil {
			t.Fatalf("SlicePage(page %d) error = %v", pages, err)
		}
		if page.TotalSize != int64(len(items)) {
			t.Fatalf("TotalSize = %d, want %d", page.TotalSize, len(items))
		}
		collected = append(collected, page.Items...)
		pages++
		if page.NextPageToken == "" {
			break
		}
		token = page.NextPageToken
	}
	if pages != 3 {
		t.Fatalf("pages = %d, want 3", pages)
	}
	if diff := cmp.Diff(items, collected); diff != "" {
		t.Fatalf("collected mismatch (-want +got):\n%s", diff)
	}

	skipped, err := SlicePage(p, items, Request{PageSize: 2, Skip: 4}, TokenOptions{Fingerprint: fp})
	if err != nil {
		t.Fatalf("SlicePage(skip=4) error = %v", err)
	}
	if diff := cmp.Diff([]string{"e", "f"}, skipped.Items); diff != "" {
		t.Fatalf("skipped items mismatch (-want +got):\n%s", diff)
	}
	if skipped.NextPageToken == "" {
		t.Fatal("expected non-empty NextPageToken when 1 item remains")
	}

	beyond, err := SlicePage(p, items, Request{PageSize: 2, Skip: 100}, TokenOptions{Fingerprint: fp})
	if err != nil {
		t.Fatalf("SlicePage(skip=100) error = %v", err)
	}
	if len(beyond.Items) != 0 || beyond.NextPageToken != "" || beyond.TotalSize != 7 {
		t.Fatalf("SlicePage(beyond) = %+v, want empty items, empty token, TotalSize=7", beyond)
	}

	empty, err := SlicePage(p, []string(nil), Request{PageSize: 2})
	if err != nil {
		t.Fatalf("SlicePage(empty) error = %v", err)
	}
	if len(empty.Items) != 0 || empty.NextPageToken != "" || empty.TotalSize != 0 {
		t.Fatalf("SlicePage(empty) = %+v, want empty page", empty)
	}
}

func TestNilPagerSafe(t *testing.T) {
	var p *Pager
	if p.Codec() != nil || p.DefaultPageSize() != 0 || p.MaxPageSize() != 0 {
		t.Fatal("nil Pager accessors returned non-zero values")
	}
	if _, err := p.Parse(Request{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("nil.Parse() error = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := p.Encode(Cursor{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("nil.Encode() error = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := p.EncodeNext(Resolved{}, Cursor{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("nil.EncodeNext() error = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := p.EncodeDegradedSkip(Cursor{}, 1); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("nil.EncodeDegradedSkip() error = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := BuildPage(p, Resolved{PageSize: 1}, []int{1}, func(int) (Cursor, error) { return Cursor{}, nil }); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("BuildPage(nil) error = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := SlicePage(p, []int{1, 2}, Request{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("SlicePage(nil) error = %v, want %v", err, ErrInvalidOption)
	}
}

func BenchmarkPagerParseAndEncode(b *testing.B) {
	p := MustNewPager(MustNewAESGCM(testKey(1, 32)), PagerConfig{AllowSkip: true})
	fp := NewFingerprint("publishers/1", "create_time desc")
	tokOpts := TokenOptions{Fingerprint: fp}
	tok, err := p.Encode(Cursor{Keys: []KeyValue{Int64Key(100), StringKey("id-100")}, Offset: 100}, tokOpts)
	if err != nil {
		b.Fatal(err)
	}
	req := Request{PageSize: 25, PageToken: tok}

	b.ReportAllocs()
	for b.Loop() {
		res, err := p.Parse(req, tokOpts)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := p.EncodeNext(res, res.Cursor); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBuildPage(b *testing.B) {
	p := MustNewPager(MustNewAESGCM(testKey(1, 32)), PagerConfig{DisableExpiry: true})
	fp := NewFingerprint("publishers/1", "id")
	res, err := p.Parse(Request{PageSize: 25}, TokenOptions{Fingerprint: fp})
	if err != nil {
		b.Fatal(err)
	}
	rows := make([]string, 26)
	for i := range rows {
		rows[i] = "book-item"
	}
	cursorOf := func(s string) (Cursor, error) {
		return Cursor{Keys: []KeyValue{StringKey(s)}}, nil
	}

	b.ReportAllocs()
	for b.Loop() {
		page, err := BuildPage(p, res, rows, cursorOf)
		if err != nil || len(page.Items) != 25 || page.NextPageToken == "" {
			b.Fatal(err)
		}
	}
}
