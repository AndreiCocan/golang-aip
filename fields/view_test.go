package fields

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const viewWithStats View = 3

func testBookViewRegistry() *ViewRegistry {
	s := testBookSchema()
	return MustNewViewRegistry(s, []ViewSpec{
		{View: ViewBasic, Paths: []string{"name", "title", "author.given_name"}},
		{View: ViewFull, All: true},
		{View: viewWithStats, Name: "WITH_STATS", Paths: []string{"name", "title", "rating", "meta"}},
	})
}

func TestViewString(t *testing.T) {
	tests := []struct {
		v    View
		want string
	}{
		{v: ViewUnspecified, want: "UNSPECIFIED"},
		{v: ViewBasic, want: "BASIC"},
		{v: ViewFull, want: "FULL"},
		{v: View(3), want: "VIEW(3)"},
	}
	for _, tc := range tests {
		if got := tc.v.String(); got != tc.want {
			t.Errorf("View(%d).String() = %q, want %q", tc.v, got, tc.want)
		}
	}
}

func TestNewViewRegistryErrors(t *testing.T) {
	s := testBookSchema()

	tests := []struct {
		name      string
		schema    *Schema
		views     []ViewSpec
		opts      []ViewOptions
		wantCause error
	}{
		{name: "nil_schema", schema: nil, views: []ViewSpec{{View: ViewBasic, All: true}}, wantCause: ErrInvalidSchema},
		{name: "empty_views", schema: s, views: nil, wantCause: ErrInvalidViewSpec},
		{name: "unspecified_view", schema: s, views: []ViewSpec{{View: ViewUnspecified, All: true}}, wantCause: ErrInvalidViewSpec},
		{name: "negative_view", schema: s, views: []ViewSpec{{View: View(-1), All: true}}, wantCause: ErrInvalidViewSpec},
		{
			name:   "duplicate_view",
			schema: s,
			views: []ViewSpec{
				{View: ViewBasic, Paths: []string{"name"}},
				{View: ViewBasic, Paths: []string{"title"}},
			},
			wantCause: ErrInvalidViewSpec,
		},
		{
			name:   "duplicate_name",
			schema: s,
			views: []ViewSpec{
				{View: ViewBasic, Name: "SUMMARY", Paths: []string{"name"}},
				{View: ViewFull, Name: "SUMMARY", All: true},
			},
			wantCause: ErrInvalidViewSpec,
		},
		{name: "custom_view_missing_name", schema: s, views: []ViewSpec{{View: View(3), Paths: []string{"name"}}}, wantCause: ErrInvalidViewSpec},
		{name: "invalid_name_unspecified", schema: s, views: []ViewSpec{{View: ViewBasic, Name: "UNSPECIFIED", Paths: []string{"name"}}}, wantCause: ErrInvalidViewSpec},
		{name: "both_all_and_paths", schema: s, views: []ViewSpec{{View: ViewBasic, All: true, Paths: []string{"name"}}}, wantCause: ErrInvalidViewSpec},
		{name: "neither_all_nor_paths", schema: s, views: []ViewSpec{{View: ViewBasic}}, wantCause: ErrInvalidViewSpec},
		{name: "wildcard_in_paths", schema: s, views: []ViewSpec{{View: ViewBasic, Paths: []string{"*"}}}, wantCause: ErrInvalidViewSpec},
		{name: "unknown_field_in_paths", schema: s, views: []ViewSpec{{View: ViewBasic, Paths: []string{"missing"}}}, wantCause: ErrInvalidViewSpec},
		{name: "input_only_in_paths", schema: s, views: []ViewSpec{{View: ViewBasic, Paths: []string{"ttl"}}}, wantCause: ErrInvalidViewSpec},
		{name: "default_view_not_registered", schema: s, views: []ViewSpec{{View: ViewFull, All: true}}, wantCause: ErrInvalidViewSpec},
		{name: "invalid_default_view_opt", schema: s, views: []ViewSpec{{View: ViewBasic, All: true}}, opts: []ViewOptions{{DefaultView: View(-1)}}, wantCause: ErrInvalidOption},
		{name: "invalid_domain_opt", schema: s, views: []ViewSpec{{View: ViewBasic, All: true}}, opts: []ViewOptions{{ErrorDomain: "bad domain"}}, wantCause: ErrInvalidOption},
		{name: "blank_field_opt", schema: s, views: []ViewSpec{{View: ViewBasic, All: true}}, opts: []ViewOptions{{Field: "  "}}, wantCause: ErrInvalidOption},
		{name: "unregistered_default_view_opt", schema: s, views: []ViewSpec{{View: ViewBasic, All: true}}, opts: []ViewOptions{{DefaultView: ViewFull}}, wantCause: ErrInvalidViewSpec},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewViewRegistry(tc.schema, tc.views, tc.opts...)
			if !errors.Is(err, tc.wantCause) {
				t.Errorf("NewViewRegistry() err = %v, want %v", err, tc.wantCause)
			}
		})
	}
}

func TestMustNewViewRegistryPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("MustNewViewRegistry did not panic")
		}
	}()
	MustNewViewRegistry(nil, nil)
}

func TestViewRegistryResolveAndParse(t *testing.T) {
	reg := testBookViewRegistry()

	if reg.Schema() == nil || reg.DefaultView() != ViewBasic {
		t.Fatalf("Schema=%v DefaultView=%v", reg.Schema(), reg.DefaultView())
	}
	if !reg.HasView(ViewBasic) || !reg.HasView(ViewFull) || !reg.HasView(viewWithStats) || reg.HasView(ViewUnspecified) || reg.HasView(View(99)) {
		t.Error("HasView unexpected results")
	}

	t.Run("parse_view", func(t *testing.T) {
		v, err := reg.ParseView("UNSPECIFIED")
		if err != nil || v != ViewUnspecified {
			t.Fatalf("ParseView(UNSPECIFIED) = (%v, %v)", v, err)
		}
		v, err = reg.ParseView("BASIC")
		if err != nil || v != ViewBasic {
			t.Fatalf("ParseView(BASIC) = (%v, %v)", v, err)
		}
		v, err = reg.ParseView("WITH_STATS")
		if err != nil || v != viewWithStats {
			t.Fatalf("ParseView(WITH_STATS) = (%v, %v)", v, err)
		}
		_, err = reg.ParseView("UNKNOWN", ViewOptions{Field: "view"})
		assertStatusErr(t, err, ErrInvalidView, ReasonInvalidView, DefaultErrorDomain, "view")
		_, err = reg.ParseView("\xff")
		assertStatusErr(t, err, ErrInvalidUTF8, ReasonInvalidUTF8, DefaultErrorDomain, "")
	})

	t.Run("resolve_view_precomputed", func(t *testing.T) {
		pDefault, err := reg.ResolveView(ViewUnspecified)
		if err != nil {
			t.Fatalf("ResolveView(UNSPECIFIED) err: %v", err)
		}
		pBasic, err := reg.ResolveView(ViewBasic)
		if err != nil {
			t.Fatalf("ResolveView(BASIC) err: %v", err)
		}
		if pDefault != pBasic || pBasic.View() != ViewBasic || pBasic.IsAll() {
			t.Errorf("expected same precomputed ViewBasic plan")
		}
		pFull, err := reg.ResolveView(ViewFull)
		if err != nil {
			t.Fatalf("ResolveView(FULL) err: %v", err)
		}
		if !pFull.IsAll() || pFull.View() != ViewFull || pFull.Covers("ttl") {
			t.Error("ViewFull plan mismatch")
		}
		pStats, err := reg.ResolveView(viewWithStats)
		if err != nil {
			t.Fatalf("ResolveView(WITH_STATS) err: %v", err)
		}
		if pStats.Covers("meta.audit_token") || !pStats.Covers("meta.summary") {
			t.Error("WITH_STATS should expand meta and strip INPUT_ONLY meta.audit_token")
		}
		_, err = reg.ResolveView(View(99))
		assertStatusErr(t, err, ErrInvalidView, ReasonInvalidView, DefaultErrorDomain, "")
	})

	t.Run("resolve_intersects_view_and_mask", func(t *testing.T) {
		p1, err := reg.Resolve(ViewUnspecified, Omitted(), ViewOptions{DefaultView: ViewFull})
		if err != nil {
			t.Fatalf("Resolve with DefaultView override err: %v", err)
		}
		if p1.View() != ViewFull || !p1.IsAll() {
			t.Errorf("expected ViewFull, got view=%v isAll=%v", p1.View(), p1.IsAll())
		}

		p2, err := reg.Resolve(ViewBasic, MustParse("title,rating,author,ttl"))
		if err != nil {
			t.Fatalf("Resolve(BASIC, mask) err: %v", err)
		}
		if p2.View() != ViewBasic {
			t.Errorf("View() = %v, want BASIC", p2.View())
		}
		wantEntries := []string{"title", "author.given_name"}
		if diff := cmp.Diff(wantEntries, entryStrings(slices.Collect(p2.Entries()))); diff != "" {
			t.Errorf("intersected Entries mismatch (-want +got):\n%s", diff)
		}
		if p2.Covers("rating") || p2.Covers("ttl") || p2.Covers("author.family_name") {
			t.Error("fields outside BASIC or INPUT_ONLY must not be covered")
		}
	})

	t.Run("resolve_read_options_shared", func(t *testing.T) {
		_, err := reg.Resolve(ViewBasic, MustParse("title,nonexistent"))
		assertStatusErr(t, err, ErrUnknownField, ReasonUnknownField, DefaultErrorDomain, "")

		p, err := reg.Resolve(ViewBasic, MustParse("title,nonexistent"), ViewOptions{IgnoreUnknownPaths: true})
		if err != nil {
			t.Fatalf("Resolve(IgnoreUnknownPaths) err: %v", err)
		}
		if diff := cmp.Diff([]string{"title"}, entryStrings(slices.Collect(p.Entries()))); diff != "" {
			t.Errorf("Entries mismatch:\n%s", diff)
		}

		_, err = reg.Resolve(ViewBasic, Wildcard())
		assertStatusErr(t, err, ErrWildcardNotAllowed, ReasonWildcardNotAllowed, DefaultErrorDomain, "")

		pWC, err := reg.Resolve(ViewBasic, Wildcard(), ViewOptions{AllowWildcard: true})
		if err != nil || pWC.View() != ViewBasic || pWC.IsAll() {
			t.Fatalf("Resolve(Wildcard+Allow) = (%v, %v)", pWC, err)
		}

		pEmpty, err := reg.Resolve(ViewBasic, Empty(), ViewOptions{DisableEmptyMaskAsAll: true})
		if err != nil || !pEmpty.IsEmpty() || pEmpty.View() != ViewBasic {
			t.Fatalf("Resolve(Empty+DisableEmptyMaskAsAll) = (%v, %v)", pEmpty, err)
		}
	})

	t.Run("large_registry_map_index_and_error_domain", func(t *testing.T) {
		s := testBookSchema()
		specs := make([]ViewSpec, 10)
		specs[0] = ViewSpec{View: ViewBasic, Paths: []string{"name"}}
		specs[1] = ViewSpec{View: ViewFull, All: true}
		for i := 2; i < 10; i++ {
			specs[i] = ViewSpec{
				View:  View(i + 1),
				Name:  "CUSTOM_" + string(rune('A'+i)),
				Paths: []string{"name", "title"},
			}
		}
		large := MustNewViewRegistry(
			s,
			specs,
			ViewOptions{DefaultView: ViewFull},
			ViewOptions{ErrorDomain: "library.example.com", Field: "view"},
		)
		if large.DefaultView() != ViewFull {
			t.Errorf("DefaultView = %v, want FULL", large.DefaultView())
		}
		v, err := large.ParseView("CUSTOM_C")
		if err != nil || v != View(3) {
			t.Fatalf("ParseView(CUSTOM_C) = (%v, %v)", v, err)
		}
		p, err := large.ResolveView(View(3))
		if err != nil || p.View() != View(3) {
			t.Fatalf("ResolveView(3) = (%v, %v)", p, err)
		}
		_, err = large.ParseView("NOPE")
		assertStatusErr(t, err, ErrInvalidView, ReasonInvalidView, "library.example.com", "view")
	})

	t.Run("nil_registry_safety", func(t *testing.T) {
		var nilReg *ViewRegistry
		if nilReg.Schema() != nil || nilReg.DefaultView() != ViewUnspecified || nilReg.HasView(ViewBasic) {
			t.Error("nil ViewRegistry accessors unexpected")
		}
		if _, err := nilReg.ParseView("BASIC"); !errors.Is(err, ErrInvalidViewSpec) {
			t.Errorf("nil ParseView err = %v", err)
		}
		if _, err := nilReg.ResolveView(ViewBasic); !errors.Is(err, ErrInvalidViewSpec) {
			t.Errorf("nil ResolveView err = %v", err)
		}
		if _, err := nilReg.Resolve(ViewBasic, Omitted()); !errors.Is(err, ErrInvalidViewSpec) {
			t.Errorf("nil Resolve err = %v", err)
		}
	})
}

func BenchmarkViewRegistryResolveView(b *testing.B) {
	reg := testBookViewRegistry()
	b.ReportAllocs()
	for b.Loop() {
		plan, err := reg.ResolveView(ViewUnspecified)
		if err != nil {
			b.Fatal(err)
		}
		_ = plan
	}
}
