package fields

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func testBookSchema() *Schema {
	return MustNewSchema([]FieldSpec{
		{Name: "name", Kind: KindScalar, Behaviors: BehaviorIdentifier},
		{Name: "title", Kind: KindScalar, Behaviors: BehaviorRequired},
		{Name: "rating", Kind: KindScalar, Behaviors: BehaviorOptional},
		{Name: "region", Kind: KindScalar, Behaviors: BehaviorRequired | BehaviorImmutable},
		{Name: "tier", Kind: KindScalar, Behaviors: BehaviorOptional | BehaviorImmutable},
		{Name: "create_time", Kind: KindScalar, Behaviors: BehaviorOutputOnly | BehaviorImmutable},
		{Name: "update_time", Kind: KindScalar, Behaviors: BehaviorOutputOnly},
		{Name: "etag", Kind: KindScalar},
		{Name: "ttl", Kind: KindScalar, Behaviors: BehaviorInputOnly | BehaviorOptional},
		{
			Name:      "author",
			Kind:      KindMessage,
			Behaviors: BehaviorOptional,
			Fields: []FieldSpec{
				{Name: "given_name", Kind: KindScalar, Behaviors: BehaviorRequired},
				{Name: "family_name", Kind: KindScalar, Behaviors: BehaviorOptional},
			},
		},
		{
			Name:      "meta",
			Kind:      KindMessage,
			Behaviors: BehaviorOptional,
			Fields: []FieldSpec{
				{Name: "summary", Kind: KindScalar, Behaviors: BehaviorRequired},
				{Name: "notes", Kind: KindScalar, Behaviors: BehaviorOptional},
				{Name: "server_id", Kind: KindScalar, Behaviors: BehaviorOutputOnly},
				{Name: "origin", Kind: KindScalar, Behaviors: BehaviorImmutable},
				{Name: "audit_token", Kind: KindScalar, Behaviors: BehaviorInputOnly | BehaviorOptional},
			},
		},
		{
			Name:      "authors",
			Kind:      KindRepeated,
			Behaviors: BehaviorOptional,
			Fields: []FieldSpec{
				{Name: "given_name", Kind: KindScalar, Behaviors: BehaviorOptional},
			},
		},
		{Name: "labels", Kind: KindMap, Behaviors: BehaviorOptional},
		{
			Name:      "reviews",
			Kind:      KindMap,
			Behaviors: BehaviorOptional,
			Fields: []FieldSpec{
				{Name: "rating", Kind: KindScalar, Behaviors: BehaviorOptional},
				{Name: "created_at", Kind: KindScalar, Behaviors: BehaviorOutputOnly},
			},
		},
	})
}

func entryStrings(entries []Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.String()
	}
	return out
}

func fieldPaths(fields []*Field) []string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = f.Path()
	}
	return out
}

func pathStrings(paths []Path) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = p.String()
	}
	return out
}

func TestUpdateModeString(t *testing.T) {
	tests := []struct {
		m    UpdateMode
		want string
	}{
		{m: UpdateModeNoOp, want: "NO_OP"},
		{m: UpdateModePartial, want: "PARTIAL"},
		{m: UpdateModeFullReplace, want: "FULL_REPLACE"},
		{m: UpdateModeOmitted, want: "OMITTED"},
		{m: UpdateModeCreate, want: "CREATE"},
		{m: UpdateMode(99), want: "UPDATE_MODE(99)"},
	}
	for _, tc := range tests {
		if got := tc.m.String(); got != tc.want {
			t.Errorf("UpdateMode(%d).String() = %q, want %q", tc.m, got, tc.want)
		}
	}
}

func TestResolveUpdateModes(t *testing.T) {
	s := testBookSchema()

	t.Run("empty_mask_noop", func(t *testing.T) {
		plan, err := s.ResolveUpdate(Empty())
		if err != nil {
			t.Fatalf("ResolveUpdate(Empty) err: %v", err)
		}
		if plan.Mode() != UpdateModeNoOp || !plan.IsNoOp() || plan.IsFullReplace() {
			t.Errorf("unexpected mode=%v isNoOp=%v isFullReplace=%v", plan.Mode(), plan.IsNoOp(), plan.IsFullReplace())
		}
		if plan.Schema() != s {
			t.Error("plan.Schema() != s")
		}
		if len(slices.Collect(plan.Entries())) != 0 {
			t.Error("expected 0 entries")
		}
	})

	t.Run("wildcard_full_replace", func(t *testing.T) {
		plan, err := s.ResolveUpdate(Wildcard())
		if err != nil {
			t.Fatalf("ResolveUpdate(Wildcard) err: %v", err)
		}
		if plan.Mode() != UpdateModeFullReplace || plan.IsNoOp() || !plan.IsFullReplace() {
			t.Errorf("unexpected mode=%v isNoOp=%v isFullReplace=%v", plan.Mode(), plan.IsNoOp(), plan.IsFullReplace())
		}
		wantEntries := []string{
			"title", "rating", "ttl", "author",
			"meta.summary", "meta.notes", "meta.audit_token",
			"authors", "labels", "reviews",
		}
		if diff := cmp.Diff(wantEntries, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch (-want +got):\n%s", diff)
		}
		wantImmutables := []string{"name", "region", "tier", "meta.origin"}
		if diff := cmp.Diff(wantImmutables, fieldPaths(slices.Collect(plan.ImmutableFields()))); diff != "" {
			t.Errorf("ImmutableFields mismatch (-want +got):\n%s", diff)
		}
		wantRequired := []string{"title", "author.given_name", "meta.summary"}
		if diff := cmp.Diff(wantRequired, fieldPaths(slices.Collect(plan.RequiredFields()))); diff != "" {
			t.Errorf("RequiredFields mismatch (-want +got):\n%s", diff)
		}
		if !plan.Covers("author.given_name") || plan.Covers("create_time") || plan.Covers("etag") || plan.Covers("region") {
			t.Error("Covers mismatch on FullReplace")
		}
	})

	t.Run("wildcard_rejected_when_disabled", func(t *testing.T) {
		_, err := s.ResolveUpdate(Wildcard(), UpdateOptions{DisableWildcard: true})
		assertStatusErr(t, err, ErrWildcardNotAllowed, ReasonWildcardNotAllowed, DefaultErrorDomain, "")
	})

	t.Run("omitted_without_populated_func", func(t *testing.T) {
		plan, err := s.ResolveUpdate(Omitted())
		if err != nil {
			t.Fatalf("ResolveUpdate(Omitted) err: %v", err)
		}
		if plan.Mode() != UpdateModeOmitted || plan.IsNoOp() || plan.IsFullReplace() {
			t.Errorf("unexpected mode=%v isNoOp=%v isFullReplace=%v", plan.Mode(), plan.IsNoOp(), plan.IsFullReplace())
		}
		if !plan.Covers("title") || plan.Covers("region") || plan.Covers("etag") {
			t.Error("Covers mismatch on Omitted")
		}
	})

	t.Run("omitted_with_populated_func", func(t *testing.T) {
		populated := map[string]bool{
			"title":             true,
			"author.given_name": true,
			"update_time":       true,
			"region":            true,
		}
		plan, err := s.ResolveUpdate(Omitted(), UpdateOptions{Populated: func(p string) bool { return populated[p] }})
		if err != nil {
			t.Fatalf("ResolveUpdate(Omitted+Populated) err: %v", err)
		}
		if plan.Mode() != UpdateModeOmitted {
			t.Fatalf("Mode() = %v, want OMITTED", plan.Mode())
		}
		if diff := cmp.Diff([]string{"title", "author.given_name"}, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]string{"region"}, fieldPaths(slices.Collect(plan.ImmutableFields()))); diff != "" {
			t.Errorf("ImmutableFields mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]string{"region", "update_time"}, fieldPaths(slices.Collect(plan.IgnoredFields()))); diff != "" {
			t.Errorf("IgnoredFields mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("allow_missing_create_ignores_mask", func(t *testing.T) {
		badMask := MustParse("nonexistent_field")
		truthy := map[string]bool{
			"title":  true,
			"region": true,
		}
		plan, err := s.ResolveUpdate(
			badMask,
			UpdateOptions{AllowMissingCreate: true},
			UpdateOptions{Truthy: func(p string) bool { return truthy[p] }},
		)
		if err != nil {
			t.Fatalf("ResolveUpdate(AllowMissingCreate) err: %v", err)
		}
		if plan.Mode() != UpdateModeCreate || plan.IsNoOp() {
			t.Fatalf("Mode() = %v, IsNoOp() = %v", plan.Mode(), plan.IsNoOp())
		}
		wantEntries := []string{
			"name", "title", "rating", "region", "tier", "ttl", "author",
			"meta.summary", "meta.notes", "meta.origin", "meta.audit_token",
			"authors", "labels", "reviews",
		}
		if diff := cmp.Diff(wantEntries, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch (-want +got):\n%s", diff)
		}
		if plan.Covers("create_time") || plan.Covers("update_time") || plan.Covers("etag") || plan.Covers("meta.server_id") {
			t.Error("output_only or etag should be stripped in UpdateModeCreate")
		}
		if !plan.Covers("name") || !plan.Covers("region") || !plan.Covers("meta.origin") {
			t.Error("identifier and immutable fields should be included in UpdateModeCreate")
		}
		if len(slices.Collect(plan.ImmutableFields())) != 0 {
			t.Error("ImmutableFields should be empty in UpdateModeCreate")
		}
	})
}

func TestResolveUpdatePartialAndParentExpansion(t *testing.T) {
	s := testBookSchema()

	t.Run("validates_every_path_before_subsumption", func(t *testing.T) {
		m := MustParse("author,author.unknown_subfield")
		_, err := s.ResolveUpdate(m, UpdateOptions{Field: "update_mask"})
		assertStatusErr(t, err, ErrUnknownField, ReasonUnknownField, DefaultErrorDomain, "update_mask")
	})

	t.Run("subsumes_valid_descendant", func(t *testing.T) {
		m := MustParse("author.given_name,author,title,title")
		plan, err := s.ResolveUpdate(m)
		if err != nil {
			t.Fatalf("ResolveUpdate err: %v", err)
		}
		if diff := cmp.Diff([]string{"author", "title"}, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]string{"author", "title"}, pathStrings(slices.Collect(plan.Paths()))); diff != "" {
			t.Errorf("Paths mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]string{"author", "title"}, fieldPaths(slices.Collect(plan.Fields()))); diff != "" {
			t.Errorf("Fields mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("expands_parent_with_non_writable_children", func(t *testing.T) {
		m := MustParse("meta,update_time,etag,region")
		plan, err := s.ResolveUpdate(m)
		if err != nil {
			t.Fatalf("ResolveUpdate err: %v", err)
		}
		wantEntries := []string{"meta.summary", "meta.notes", "meta.audit_token"}
		if diff := cmp.Diff(wantEntries, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch (-want +got):\n%s", diff)
		}
		wantImmutables := []string{"region", "meta.origin"}
		if diff := cmp.Diff(wantImmutables, fieldPaths(slices.Collect(plan.ImmutableFields()))); diff != "" {
			t.Errorf("ImmutableFields mismatch (-want +got):\n%s", diff)
		}
		wantIgnoredPaths := []string{"update_time", "etag", "region"}
		if diff := cmp.Diff(wantIgnoredPaths, pathStrings(slices.Collect(plan.IgnoredPaths()))); diff != "" {
			t.Errorf("IgnoredPaths mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("only_output_only_paths_becomes_noop", func(t *testing.T) {
		m := MustParse("create_time,update_time,etag")
		plan, err := s.ResolveUpdate(m)
		if err != nil {
			t.Fatalf("ResolveUpdate err: %v", err)
		}
		if plan.Mode() != UpdateModePartial || !plan.IsNoOp() {
			t.Errorf("Mode=%v IsNoOp=%v", plan.Mode(), plan.IsNoOp())
		}
	})

	t.Run("map_and_collection_extensions", func(t *testing.T) {
		m := MustParse("labels.0,reviews.`John Smith`,authors.*.given_name", ParseOptions{AllowMapKeys: true, AllowCollectionWildcards: true})
		plan, err := s.ResolveUpdate(m, UpdateOptions{AllowMapKeys: true, AllowCollectionWildcards: true})
		if err != nil {
			t.Fatalf("ResolveUpdate with extensions err: %v", err)
		}
		wantEntries := []string{"labels.0", "reviews.`John Smith`.rating", "authors.*.given_name"}
		if diff := cmp.Diff(wantEntries, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch (-want +got):\n%s", diff)
		}

		_, err = s.ResolveUpdate(m)
		assertStatusErr(t, err, ErrMapKeyNotAllowed, ReasonMapKeyNotAllowed, DefaultErrorDomain, "")
	})

	t.Run("numeric_segment_rejected_on_repeated_allowed_on_map", func(t *testing.T) {
		mRep := MustParse("authors.0", ParseOptions{AllowMapKeys: true})
		_, err := s.ResolveUpdate(mRep, UpdateOptions{AllowMapKeys: true})
		assertStatusErr(t, err, ErrRepeatedIndexNotAllowed, ReasonRepeatedIndexNotAllowed, DefaultErrorDomain, "")

		mMap := MustParse("labels.0", ParseOptions{AllowMapKeys: true})
		plan, err := s.ResolveUpdate(mMap, UpdateOptions{AllowMapKeys: true})
		if err != nil {
			t.Fatalf("labels.0 on map failed: %v", err)
		}
		if diff := cmp.Diff([]string{"labels.0"}, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch:\n%s", diff)
		}
	})

	t.Run("non_terminal_repeated_rejected", func(t *testing.T) {
		m := MustParse("authors.given_name")
		_, err := s.ResolveUpdate(m)
		assertStatusErr(t, err, ErrNonTerminalRepeated, ReasonNonTerminalRepeated, DefaultErrorDomain, "")
	})

	t.Run("traversal_error_cases", func(t *testing.T) {
		tests := []struct {
			name         string
			maskStr      string
			parseOpts    []ParseOptions
			updateOpts   []UpdateOptions
			wantSentinel error
			wantReason   string
		}{
			{
				name:         "traverse_into_scalar",
				maskStr:      "title.sub",
				wantSentinel: ErrUnknownField,
				wantReason:   ReasonUnknownField,
			},
			{
				name:         "wildcard_on_scalar",
				maskStr:      "title.*",
				parseOpts:    []ParseOptions{{AllowCollectionWildcards: true}},
				updateOpts:   []UpdateOptions{{AllowCollectionWildcards: true}},
				wantSentinel: ErrWildcardNotAllowed,
				wantReason:   ReasonWildcardNotAllowed,
			},
			{
				name:         "wildcard_on_message",
				maskStr:      "author.*",
				parseOpts:    []ParseOptions{{AllowCollectionWildcards: true}},
				updateOpts:   []UpdateOptions{{AllowCollectionWildcards: true}},
				wantSentinel: ErrWildcardNotAllowed,
				wantReason:   ReasonWildcardNotAllowed,
			},
			{
				name:         "map_key_on_message",
				maskStr:      "author.`k`",
				parseOpts:    []ParseOptions{{AllowMapKeys: true}},
				updateOpts:   []UpdateOptions{{AllowMapKeys: true}},
				wantSentinel: ErrUnknownField,
				wantReason:   ReasonUnknownField,
			},
			{
				name:         "map_key_on_scalar_disabled",
				maskStr:      "title.`k`",
				parseOpts:    []ParseOptions{{AllowMapKeys: true}},
				wantSentinel: ErrMapKeyNotAllowed,
				wantReason:   ReasonMapKeyNotAllowed,
			},
			{
				name:         "collection_wildcard_disabled_on_repeated",
				maskStr:      "authors.*.given_name",
				parseOpts:    []ParseOptions{{AllowCollectionWildcards: true}},
				wantSentinel: ErrWildcardNotAllowed,
				wantReason:   ReasonWildcardNotAllowed,
			},
			{
				name:         "collection_wildcard_disabled_on_map",
				maskStr:      "reviews.*.rating",
				parseOpts:    []ParseOptions{{AllowCollectionWildcards: true}},
				wantSentinel: ErrWildcardNotAllowed,
				wantReason:   ReasonWildcardNotAllowed,
			},
			{
				name:         "map_key_disabled_on_map",
				maskStr:      "labels.env",
				wantSentinel: ErrMapKeyNotAllowed,
				wantReason:   ReasonMapKeyNotAllowed,
			},
			{
				name:         "unknown_child_after_map_key",
				maskStr:      "reviews.smith.unknown",
				parseOpts:    []ParseOptions{{AllowMapKeys: true}},
				updateOpts:   []UpdateOptions{{AllowMapKeys: true}},
				wantSentinel: ErrUnknownField,
				wantReason:   ReasonUnknownField,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				m := MustParse(tc.maskStr, tc.parseOpts...)
				_, err := s.ResolveUpdate(m, tc.updateOpts...)
				assertStatusErr(t, err, tc.wantSentinel, tc.wantReason, DefaultErrorDomain, "")
			})
		}
	})

	t.Run("entry_and_plan_iterators", func(t *testing.T) {
		rp, err := s.ResolveRead(MustParse("title,author.given_name"))
		if err != nil {
			t.Fatalf("ResolveRead err: %v", err)
		}
		if rp.Schema() != s {
			t.Error("rp.Schema() != s")
		}
		entries := slices.Collect(rp.Entries())
		if len(entries) != 2 || entries[0].Path().String() != "title" || entries[0].Field().Name() != "title" {
			t.Fatalf("unexpected ReadPlan entries: %+v", entries)
		}
		if diff := cmp.Diff([]string{"title", "author.given_name"}, pathStrings(slices.Collect(rp.Paths()))); diff != "" {
			t.Errorf("ReadPlan.Paths mismatch:\n%s", diff)
		}
		if diff := cmp.Diff([]string{"title", "author.given_name"}, fieldPaths(slices.Collect(rp.Fields()))); diff != "" {
			t.Errorf("ReadPlan.Fields mismatch:\n%s", diff)
		}

		cp, err := s.ResolveCreate(CreateOptions{ErrorDomain: "library.example.com"})
		if err != nil {
			t.Fatalf("ResolveCreate err: %v", err)
		}
		if len(slices.Collect(cp.Entries())) == 0 || len(slices.Collect(cp.Paths())) == 0 || len(slices.Collect(cp.Fields())) == 0 {
			t.Error("CreatePlan iterators should be non-empty")
		}
	})
}

func TestImmutableAndRequiredVerification(t *testing.T) {
	s := testBookSchema()

	t.Run("immutable_violations_collected_in_schema_order", func(t *testing.T) {
		m := MustParse("meta,tier,region")
		changed := map[string]bool{
			"meta.origin": true,
			"region":      true,
			"tier":        false,
		}
		_, err := s.ResolveUpdate(m, UpdateOptions{Changed: func(p string) bool { return changed[p] }})
		assertStatusErr(t, err, ErrImmutableField, ReasonImmutableField, DefaultErrorDomain, "region")
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
		if !ok {
			t.Fatal("missing BadRequest detail")
		}
		gotFields := make([]string, len(br.FieldViolations))
		for i, fv := range br.FieldViolations {
			gotFields[i] = fv.Field
		}
		if diff := cmp.Diff([]string{"region", "meta.origin"}, gotFields); diff != "" {
			t.Errorf("immutable violations order mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("skip_immutable_check_skips_in_resolve_and_verify", func(t *testing.T) {
		calls := 0
		changed := func(string) bool {
			calls++
			return true
		}
		plan, err := s.ResolveUpdate(MustParse("region,title"), UpdateOptions{Changed: changed, SkipImmutableCheck: true})
		if err != nil {
			t.Fatalf("ResolveUpdate(SkipImmutableCheck) err: %v", err)
		}
		if calls != 0 {
			t.Errorf("changed callback called %d times, want 0", calls)
		}
		if plan.Covers("region") || !plan.Covers("title") {
			t.Error("region must remain excluded from writable entries")
		}
		if err := plan.VerifyImmutable(changed); err != nil {
			t.Fatalf("plan.VerifyImmutable err: %v", err)
		}
		if err := s.VerifyImmutable(changed, UpdateOptions{SkipImmutableCheck: true}); err != nil {
			t.Fatalf("VerifyImmutable(SkipImmutableCheck) err: %v", err)
		}
		if calls != 0 {
			t.Errorf("changed callback called %d times, want 0", calls)
		}
	})

	t.Run("verify_immutable_standalone", func(t *testing.T) {
		err := s.VerifyImmutable(func(p string) bool { return p == "tier" || p == "name" })
		assertStatusErr(t, err, ErrImmutableField, ReasonImmutableField, DefaultErrorDomain, "name")
		br, _ := aipstatus.DetailAs[aipstatus.BadRequest](err)
		if len(br.FieldViolations) != 2 || br.FieldViolations[0].Field != "name" || br.FieldViolations[1].Field != "tier" {
			t.Errorf("unexpected violations: %+v", br.FieldViolations)
		}
	})

	t.Run("required_independent_nesting", func(t *testing.T) {
		err := s.VerifyRequired(func(p string) bool {
			return p == "title" || p == "region"
		})
		if err != nil {
			t.Fatalf("optional parent absent should pass, got: %v", err)
		}

		err = s.VerifyRequired(func(p string) bool {
			return p == "title" || p == "region" || p == "author" || p == "meta"
		})
		assertStatusErr(t, err, ErrRequiredFieldMissing, ReasonRequiredFieldMissing, DefaultErrorDomain, "author.given_name")
		br, _ := aipstatus.DetailAs[aipstatus.BadRequest](err)
		gotFields := make([]string, len(br.FieldViolations))
		for i, fv := range br.FieldViolations {
			gotFields[i] = fv.Field
		}
		if diff := cmp.Diff([]string{"author.given_name", "meta.summary"}, gotFields); diff != "" {
			t.Errorf("required violations mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("partial_update_optional_parent_with_output_only_child_cleared", func(t *testing.T) {
		plan, err := s.ResolveUpdate(MustParse("meta"), UpdateOptions{Truthy: func(string) bool { return false }})
		if err != nil {
			t.Fatalf("clearing optional parent meta should pass, got: %v", err)
		}
		if err := plan.VerifyRequired(func(p string) bool { return p == "meta" }); !errors.Is(err, ErrRequiredFieldMissing) {
			t.Errorf("populated meta without summary err = %v, want ErrRequiredFieldMissing", err)
		}
	})

	t.Run("partial_update_explicit_required_subfield_falsy_fails", func(t *testing.T) {
		_, err := s.ResolveUpdate(MustParse("author.given_name"), UpdateOptions{Truthy: func(string) bool { return false }})
		assertStatusErr(t, err, ErrRequiredFieldMissing, ReasonRequiredFieldMissing, DefaultErrorDomain, "author.given_name")
	})

	t.Run("partial_update_optional_sibling_does_not_require_untouched_required_field", func(t *testing.T) {
		_, err := s.ResolveUpdate(MustParse("author.family_name"), UpdateOptions{Truthy: func(string) bool { return false }})
		if err != nil {
			t.Fatalf("updating author.family_name should not check author.given_name, got: %v", err)
		}
	})

	t.Run("omitted_without_populated_func_verify_required_optional_parent_with_output_only_child", func(t *testing.T) {
		schema := MustNewSchema([]FieldSpec{
			{
				Name:      "author",
				Kind:      KindMessage,
				Behaviors: BehaviorOptional,
				Fields: []FieldSpec{
					{Name: "id", Kind: KindScalar, Behaviors: BehaviorOutputOnly},
					{Name: "family_name", Kind: KindScalar, Behaviors: BehaviorRequired},
				},
			},
		})

		plan, err := schema.ResolveUpdate(Omitted())
		if err != nil {
			t.Fatalf("ResolveUpdate(Omitted) err: %v", err)
		}
		if err := plan.VerifyRequired(func(string) bool { return false }); err != nil {
			t.Fatalf("VerifyRequired with absent optional parent err = %v, want nil", err)
		}
		err = plan.VerifyRequired(func(p string) bool { return p == "author" })
		assertStatusErr(t, err, ErrRequiredFieldMissing, ReasonRequiredFieldMissing, DefaultErrorDomain, "author.family_name")

		if err := plan.VerifyRequired(func(p string) bool { return p == "author" || p == "author.family_name" }); err != nil {
			t.Fatalf("VerifyRequired with populated required child err = %v, want nil", err)
		}
	})
}

func TestMapKeySameAsFieldNameExpansion(t *testing.T) {
	reviewFields := []FieldSpec{
		{Name: "rating", Kind: KindScalar, Behaviors: BehaviorOptional},
		{Name: "created_at", Kind: KindScalar, Behaviors: BehaviorOutputOnly},
		{Name: "reviewer_id", Kind: KindScalar, Behaviors: BehaviorImmutable},
		{Name: "secret_token", Kind: KindScalar, Behaviors: BehaviorInputOnly},
	}
	schema := MustNewSchema([]FieldSpec{
		{
			Name:      "reviews",
			Kind:      KindMap,
			Behaviors: BehaviorOptional,
			Fields:    reviewFields,
		},
		{
			Name:      "meta",
			Kind:      KindMessage,
			Behaviors: BehaviorOptional,
			Fields: []FieldSpec{
				{
					Name:      "reviews",
					Kind:      KindMap,
					Behaviors: BehaviorOptional,
					Fields:    reviewFields,
				},
			},
		},
	})

	t.Run("resolve_update_expands_unquoted_key_matching_map_name", func(t *testing.T) {
		m := MustParse("reviews.reviews,meta.reviews.reviews", ParseOptions{AllowMapKeys: true})
		plan, err := schema.ResolveUpdate(m, UpdateOptions{AllowMapKeys: true})
		if err != nil {
			t.Fatalf("ResolveUpdate err: %v", err)
		}
		wantEntries := []string{
			"reviews.reviews.rating",
			"reviews.reviews.secret_token",
			"meta.reviews.reviews.rating",
			"meta.reviews.reviews.secret_token",
		}
		if diff := cmp.Diff(wantEntries, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch (-want +got):\n%s", diff)
		}
		wantImmutables := []string{"reviews.reviewer_id", "meta.reviews.reviewer_id"}
		if diff := cmp.Diff(wantImmutables, fieldPaths(slices.Collect(plan.ImmutableFields()))); diff != "" {
			t.Errorf("ImmutableFields mismatch (-want +got):\n%s", diff)
		}
		err = plan.VerifyImmutable(func(p string) bool { return p == "reviews.reviewer_id" })
		assertStatusErr(t, err, ErrImmutableField, ReasonImmutableField, DefaultErrorDomain, "reviews.reviewer_id")
	})

	t.Run("resolve_read_expands_unquoted_key_matching_map_name", func(t *testing.T) {
		m := MustParse("reviews.reviews,meta.reviews.reviews", ParseOptions{AllowMapKeys: true})
		plan, err := schema.ResolveRead(m, ReadOptions{AllowMapKeys: true})
		if err != nil {
			t.Fatalf("ResolveRead err: %v", err)
		}
		wantEntries := []string{
			"reviews.reviews.rating",
			"reviews.reviews.created_at",
			"reviews.reviews.reviewer_id",
			"meta.reviews.reviews.rating",
			"meta.reviews.reviews.created_at",
			"meta.reviews.reviews.reviewer_id",
		}
		if diff := cmp.Diff(wantEntries, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch (-want +got):\n%s", diff)
		}
		if plan.Covers("reviews.reviews.secret_token") || plan.Covers("meta.reviews.reviews.secret_token") {
			t.Error("INPUT_ONLY field must be stripped when map key matches map field name")
		}
	})

	t.Run("targeting_map_field_itself_does_not_expand", func(t *testing.T) {
		m := MustParse("reviews,meta.reviews")
		up, err := schema.ResolveUpdate(m)
		if err != nil {
			t.Fatalf("ResolveUpdate err: %v", err)
		}
		if diff := cmp.Diff([]string{"reviews", "meta.reviews"}, entryStrings(slices.Collect(up.Entries()))); diff != "" {
			t.Errorf("UpdatePlan Entries mismatch (-want +got):\n%s", diff)
		}
		rp, err := schema.ResolveRead(m)
		if err != nil {
			t.Fatalf("ResolveRead err: %v", err)
		}
		if diff := cmp.Diff([]string{"reviews", "meta.reviews"}, entryStrings(slices.Collect(rp.Entries()))); diff != "" {
			t.Errorf("ReadPlan Entries mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestPlanCoversDeepPathBeyondDefaultMaxDepth(t *testing.T) {
	depth := DefaultMaxDepth + 5
	leaf := FieldSpec{Name: "leaf", Kind: KindScalar, Behaviors: BehaviorOptional}
	cur := leaf
	parts := make([]string, depth)
	parts[depth-1] = "leaf"
	for i := depth - 2; i >= 0; i-- {
		parts[i] = "nested"
		cur = FieldSpec{
			Name:      "nested",
			Kind:      KindMessage,
			Behaviors: BehaviorOptional,
			Fields:    []FieldSpec{cur},
		}
	}
	schema := MustNewSchema([]FieldSpec{cur})
	deepPath := strings.Join(parts, ".")
	m := MustParse(deepPath, ParseOptions{MaxDepth: depth})

	up, err := schema.ResolveUpdate(m)
	if err != nil {
		t.Fatalf("ResolveUpdate deep path err: %v", err)
	}
	if !up.Covers(deepPath) {
		t.Errorf("UpdatePlan.Covers(deepPath) = false, want true")
	}

	rp, err := schema.ResolveRead(m)
	if err != nil {
		t.Fatalf("ResolveRead deep path err: %v", err)
	}
	if !rp.Covers(deepPath) {
		t.Errorf("ReadPlan.Covers(deepPath) = false, want true")
	}

	cp, err := schema.ResolveCreate()
	if err != nil {
		t.Fatalf("ResolveCreate deep schema err: %v", err)
	}
	if !cp.Covers(deepPath) {
		t.Errorf("CreatePlan.Covers(deepPath) = false, want true")
	}
}

func TestDeduplicateAndSubsumePreservesEarliestOrder(t *testing.T) {
	s := testBookSchema()
	m := MustParse("title,author.given_name,rating,author,title,author.family_name")
	plan, err := s.ResolveUpdate(m)
	if err != nil {
		t.Fatalf("ResolveUpdate err: %v", err)
	}
	want := []string{"title", "rating", "author"}
	if diff := cmp.Diff(want, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
		t.Errorf("Entries mismatch (-want +got):\n%s", diff)
	}
}

func TestResolveRead(t *testing.T) {
	s := testBookSchema()

	t.Run("omitted_and_empty_return_all_readable", func(t *testing.T) {
		for _, m := range []Mask{Omitted(), Empty()} {
			plan, err := s.ResolveRead(m)
			if err != nil {
				t.Fatalf("ResolveRead(%v) err: %v", m, err)
			}
			if !plan.IsAll() || plan.IsEmpty() || plan.View() != ViewUnspecified {
				t.Errorf("unexpected plan flags: isAll=%v isEmpty=%v view=%v", plan.IsAll(), plan.IsEmpty(), plan.View())
			}
			if plan.Covers("ttl") || plan.Covers("meta.audit_token") {
				t.Error("INPUT_ONLY fields must never be readable")
			}
			if !plan.Covers("create_time") || !plan.Covers("etag") || !plan.Covers("name") || !plan.Covers("meta.server_id") {
				t.Error("readable fields should be covered")
			}
		}
	})

	t.Run("empty_disable_empty_as_all", func(t *testing.T) {
		plan, err := s.ResolveRead(Empty(), ReadOptions{DisableEmptyMaskAsAll: true})
		if err != nil {
			t.Fatalf("ResolveRead err: %v", err)
		}
		if !plan.IsEmpty() || plan.IsAll() {
			t.Errorf("unexpected IsEmpty=%v IsAll=%v", plan.IsEmpty(), plan.IsAll())
		}
	})

	t.Run("wildcard_default_rejected_and_allowed_with_option", func(t *testing.T) {
		_, err := s.ResolveRead(Wildcard())
		assertStatusErr(t, err, ErrWildcardNotAllowed, ReasonWildcardNotAllowed, DefaultErrorDomain, "")

		plan, err := s.ResolveRead(Wildcard(), ReadOptions{AllowWildcard: true})
		if err != nil {
			t.Fatalf("ResolveRead(Wildcard+Allow) err: %v", err)
		}
		if !plan.IsAll() || plan.Covers("ttl") {
			t.Error("Wildcard read plan mismatch")
		}
	})

	t.Run("explicit_mask_strips_input_only_and_expands_message", func(t *testing.T) {
		m := MustParse("title,ttl,meta")
		plan, err := s.ResolveRead(m)
		if err != nil {
			t.Fatalf("ResolveRead err: %v", err)
		}
		wantEntries := []string{"title", "meta.summary", "meta.notes", "meta.server_id", "meta.origin"}
		if diff := cmp.Diff(wantEntries, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]string{"ttl"}, pathStrings(slices.Collect(plan.IgnoredPaths()))); diff != "" {
			t.Errorf("IgnoredPaths mismatch:\n%s", diff)
		}
		if diff := cmp.Diff([]string{"ttl", "meta.audit_token"}, fieldPaths(slices.Collect(plan.IgnoredFields()))); diff != "" {
			t.Errorf("IgnoredFields mismatch:\n%s", diff)
		}
	})

	t.Run("unknown_paths_error_and_ignore_option", func(t *testing.T) {
		m := MustParse("title,does_not_exist,author.missing")
		_, err := s.ResolveRead(m)
		assertStatusErr(t, err, ErrUnknownField, ReasonUnknownField, DefaultErrorDomain, "")

		plan, err := s.ResolveRead(m, ReadOptions{IgnoreUnknownPaths: true})
		if err != nil {
			t.Fatalf("ResolveRead(IgnoreUnknownPaths) err: %v", err)
		}
		if diff := cmp.Diff([]string{"title"}, entryStrings(slices.Collect(plan.Entries()))); diff != "" {
			t.Errorf("Entries mismatch:\n%s", diff)
		}
		if diff := cmp.Diff([]string{"does_not_exist", "author.missing"}, pathStrings(slices.Collect(plan.IgnoredPaths()))); diff != "" {
			t.Errorf("IgnoredPaths mismatch:\n%s", diff)
		}
	})

	t.Run("repeated_index_never_ignored_on_read", func(t *testing.T) {
		m := MustParse("authors.0", ParseOptions{AllowMapKeys: true})
		_, err := s.ResolveRead(m, ReadOptions{AllowMapKeys: true}, ReadOptions{IgnoreUnknownPaths: true})
		assertStatusErr(t, err, ErrRepeatedIndexNotAllowed, ReasonRepeatedIndexNotAllowed, DefaultErrorDomain, "")
	})
}

func TestResolveCreate(t *testing.T) {
	s := testBookSchema()

	plan, err := s.ResolveCreate(CreateOptions{Truthy: func(p string) bool { return p == "title" || p == "region" }})
	if err != nil {
		t.Fatalf("ResolveCreate err: %v", err)
	}
	if plan.Schema() != s {
		t.Error("Schema() mismatch")
	}
	if plan.Covers("name") || plan.Covers("create_time") || plan.Covers("update_time") || plan.Covers("etag") || plan.Covers("meta.server_id") {
		t.Error("OUTPUT_ONLY, IDENTIFIER, and etag must be stripped on Create")
	}
	if !plan.Covers("title") || !plan.Covers("region") || !plan.Covers("tier") || !plan.Covers("ttl") || !plan.Covers("meta.origin") {
		t.Error("writable and immutable fields must be included on Create")
	}
	wantIgnored := []string{"name", "create_time", "update_time", "etag", "meta.server_id"}
	if diff := cmp.Diff(wantIgnored, fieldPaths(slices.Collect(plan.IgnoredFields()))); diff != "" {
		t.Errorf("IgnoredFields mismatch (-want +got):\n%s", diff)
	}
	wantRequired := []string{"title", "region", "author.given_name", "meta.summary"}
	if diff := cmp.Diff(wantRequired, fieldPaths(slices.Collect(plan.RequiredFields()))); diff != "" {
		t.Errorf("RequiredFields mismatch (-want +got):\n%s", diff)
	}

	_, err = s.ResolveCreate(CreateOptions{Truthy: func(string) bool { return false }})
	assertStatusErr(t, err, ErrRequiredFieldMissing, ReasonRequiredFieldMissing, DefaultErrorDomain, "title")

	if err := plan.VerifyRequired(func(p string) bool { return p == "title" }); !errors.Is(err, ErrRequiredFieldMissing) {
		t.Errorf("plan.VerifyRequired err = %v, want ErrRequiredFieldMissing", err)
	}
}

func TestResolveNilSchemaAndNilPlanSafety(t *testing.T) {
	var nilSchema *Schema
	if _, err := nilSchema.ResolveUpdate(Empty()); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nil.ResolveUpdate = %v, want ErrInvalidSchema", err)
	}
	if _, err := nilSchema.ResolveRead(Empty()); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nil.ResolveRead = %v, want ErrInvalidSchema", err)
	}
	if _, err := nilSchema.ResolveCreate(); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nil.ResolveCreate = %v, want ErrInvalidSchema", err)
	}
	if err := nilSchema.VerifyImmutable(func(string) bool { return false }); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nil.VerifyImmutable = %v, want ErrInvalidSchema", err)
	}
	if err := nilSchema.VerifyRequired(func(string) bool { return true }); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nil.VerifyRequired = %v, want ErrInvalidSchema", err)
	}

	s := testBookSchema()
	if _, err := s.ResolveUpdate(Omitted(), UpdateOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ResolveUpdate bad ErrorDomain = %v, want ErrInvalidOption", err)
	}
	if _, err := s.ResolveUpdate(Omitted(), UpdateOptions{Field: "   "}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ResolveUpdate blank Field = %v, want ErrInvalidOption", err)
	}
	if _, err := s.ResolveRead(Omitted(), ReadOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ResolveRead bad ErrorDomain = %v, want ErrInvalidOption", err)
	}
	if _, err := s.ResolveRead(Omitted(), ReadOptions{Field: "   "}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ResolveRead blank Field = %v, want ErrInvalidOption", err)
	}
	if _, err := s.ResolveCreate(CreateOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ResolveCreate bad ErrorDomain = %v, want ErrInvalidOption", err)
	}
	if err := s.VerifyImmutable(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("VerifyImmutable(nil) = %v, want ErrInvalidOption", err)
	}
	if err := s.VerifyRequired(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("VerifyRequired(nil) = %v, want ErrInvalidOption", err)
	}

	var up *UpdatePlan
	if up.Schema() != nil || up.Mode() != UpdateModeNoOp || !up.IsNoOp() || up.IsFullReplace() || up.Covers("a") {
		t.Error("nil UpdatePlan scalar accessors failed")
	}
	if len(slices.Collect(up.Entries())) != 0 || len(slices.Collect(up.Paths())) != 0 || len(slices.Collect(up.Fields())) != 0 ||
		len(slices.Collect(up.IgnoredPaths())) != 0 || len(slices.Collect(up.IgnoredFields())) != 0 ||
		len(slices.Collect(up.ImmutableFields())) != 0 || len(slices.Collect(up.RequiredFields())) != 0 {
		t.Error("nil UpdatePlan iterators yielded elements")
	}
	if err := up.VerifyImmutable(func(string) bool { return false }); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nil UpdatePlan.VerifyImmutable = %v", err)
	}
	if err := up.VerifyRequired(func(string) bool { return true }); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nil UpdatePlan.VerifyRequired = %v", err)
	}

	var rp *ReadPlan
	if rp.Schema() != nil || rp.View() != ViewUnspecified || rp.IsAll() || !rp.IsEmpty() || rp.Covers("a") {
		t.Error("nil ReadPlan scalar accessors failed")
	}
	if len(slices.Collect(rp.Entries())) != 0 || len(slices.Collect(rp.Paths())) != 0 || len(slices.Collect(rp.Fields())) != 0 ||
		len(slices.Collect(rp.IgnoredPaths())) != 0 || len(slices.Collect(rp.IgnoredFields())) != 0 {
		t.Error("nil ReadPlan iterators yielded elements")
	}

	var cp *CreatePlan
	if cp.Schema() != nil || cp.Covers("a") {
		t.Error("nil CreatePlan scalar accessors failed")
	}
	if len(slices.Collect(cp.Entries())) != 0 || len(slices.Collect(cp.Paths())) != 0 || len(slices.Collect(cp.Fields())) != 0 ||
		len(slices.Collect(cp.IgnoredFields())) != 0 || len(slices.Collect(cp.RequiredFields())) != 0 {
		t.Error("nil CreatePlan iterators yielded elements")
	}
	if err := cp.VerifyRequired(func(string) bool { return true }); !errors.Is(err, ErrInvalidSchema) {
		t.Errorf("nil CreatePlan.VerifyRequired = %v", err)
	}
}

func BenchmarkResolveUpdate(b *testing.B) {
	s := testBookSchema()
	m := MustParse("title,rating,author.given_name")
	b.ReportAllocs()
	for b.Loop() {
		plan, err := s.ResolveUpdate(m)
		if err != nil {
			b.Fatal(err)
		}
		_ = plan
	}
}

func TestResolveCamelCaseAliases(t *testing.T) {
	s := MustNewSchema([]FieldSpec{
		{Name: "name", Kind: KindScalar, Behaviors: BehaviorIdentifier},
		{Name: "display_name", Kind: KindScalar},
		{Name: "create_time", Kind: KindScalar, Behaviors: BehaviorOutputOnly},
		{Name: "secret_token", Kind: KindScalar, Behaviors: BehaviorInputOnly},
		{
			Name: "book_author",
			Kind: KindMessage,
			Fields: []FieldSpec{
				{Name: "given_name", Kind: KindScalar},
				{Name: "family_name", Kind: KindScalar},
			},
		},
		{
			Name: "co_authors",
			Kind: KindRepeated,
			Fields: []FieldSpec{
				{Name: "given_name", Kind: KindScalar},
			},
		},
		{
			Name: "user_reviews",
			Kind: KindMap,
			Fields: []FieldSpec{
				{Name: "star_rating", Kind: KindScalar},
			},
		},
		{Name: "user_labels", Kind: KindMap},
	}, SchemaOptions{CamelCaseAliases: true})

	t.Run("ResolveRead canonicalizes paths, deduplicates mixed casing, and preserves map keys", func(t *testing.T) {
		mask := MustParse(
			"displayName,bookAuthor.givenName,book_author.given_name,coAuthors.*.givenName,userReviews.`John Smith`.starRating,userLabels.myKey,secretToken",
			ParseOptions{AllowMapKeys: true, AllowCollectionWildcards: true},
		)
		plan, err := s.ResolveRead(mask, ReadOptions{AllowMapKeys: true, AllowCollectionWildcards: true})
		if err != nil {
			t.Fatalf("ResolveRead() error = %v", err)
		}
		var gotPaths []string
		for p := range plan.Paths() {
			gotPaths = append(gotPaths, p.String())
		}
		wantPaths := []string{
			"display_name",
			"book_author.given_name",
			"co_authors.*.given_name",
			"user_reviews.`John Smith`.star_rating",
			"user_labels.myKey",
		}
		if diff := cmp.Diff(wantPaths, gotPaths); diff != "" {
			t.Errorf("ReadPlan.Paths() mismatch (-want +got):\n%s", diff)
		}
		if !plan.Covers("display_name") || !plan.Covers("displayName") {
			t.Errorf("ReadPlan.Covers(display_name/displayName) = (%v, %v), want (true, true)", plan.Covers("display_name"), plan.Covers("displayName"))
		}
		if !plan.Covers("book_author.given_name") || !plan.Covers("bookAuthor.givenName") {
			t.Error("ReadPlan.Covers failed on nested camelCase path")
		}
		if !plan.Covers("user_labels.myKey") || !plan.Covers("userLabels.myKey") {
			t.Error("ReadPlan.Covers failed on map key path")
		}
		var ignored []string
		for p := range plan.IgnoredPaths() {
			ignored = append(ignored, p.String())
		}
		if diff := cmp.Diff([]string{"secret_token"}, ignored); diff != "" {
			t.Errorf("ReadPlan.IgnoredPaths() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("ResolveUpdate canonicalizes writable and ignored paths", func(t *testing.T) {
		mask := MustParse("displayName,bookAuthor.givenName,createTime")
		plan, err := s.ResolveUpdate(mask, UpdateOptions{SkipImmutableCheck: true})
		if err != nil {
			t.Fatalf("ResolveUpdate() error = %v", err)
		}
		var gotPaths []string
		for p := range plan.Paths() {
			gotPaths = append(gotPaths, p.String())
		}
		if diff := cmp.Diff([]string{"display_name", "book_author.given_name"}, gotPaths); diff != "" {
			t.Errorf("UpdatePlan.Paths() mismatch (-want +got):\n%s", diff)
		}
		if !plan.Covers("display_name") || !plan.Covers("displayName") {
			t.Error("UpdatePlan.Covers failed on display_name/displayName")
		}
		var ignored []string
		for p := range plan.IgnoredPaths() {
			ignored = append(ignored, p.String())
		}
		if diff := cmp.Diff([]string{"create_time"}, ignored); diff != "" {
			t.Errorf("UpdatePlan.IgnoredPaths() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("ViewRegistry resolves camelCase mask against view", func(t *testing.T) {
		reg := MustNewViewRegistry(s, []ViewSpec{
			{View: ViewBasic, Name: "BASIC", Paths: []string{"name", "display_name"}},
			{View: ViewFull, Name: "FULL", All: true},
		})
		plan, err := reg.Resolve(ViewBasic, MustParse("displayName"))
		if err != nil {
			t.Fatalf("ViewRegistry.Resolve() error = %v", err)
		}
		var gotPaths []string
		for p := range plan.Paths() {
			gotPaths = append(gotPaths, p.String())
		}
		if diff := cmp.Diff([]string{"display_name"}, gotPaths); diff != "" {
			t.Errorf("ViewRegistry plan paths mismatch (-want +got):\n%s", diff)
		}
	})
}

func BenchmarkResolveRead(b *testing.B) {
	s := testBookSchema()
	m := MustParse("name,title,author.given_name")
	b.ReportAllocs()
	for b.Loop() {
		plan, err := s.ResolveRead(m)
		if err != nil {
			b.Fatal(err)
		}
		_ = plan
	}
}

func BenchmarkResolveReadCamelCase(b *testing.B) {
	s := MustNewSchema([]FieldSpec{
		{Name: "name", Kind: KindScalar, Behaviors: BehaviorIdentifier},
		{Name: "display_name", Kind: KindScalar},
		{
			Name: "book_author",
			Kind: KindMessage,
			Fields: []FieldSpec{
				{Name: "given_name", Kind: KindScalar},
			},
		},
	}, SchemaOptions{CamelCaseAliases: true})
	m := MustParse("name,displayName,bookAuthor.givenName")
	b.ReportAllocs()
	for b.Loop() {
		plan, err := s.ResolveRead(m)
		if err != nil {
			b.Fatal(err)
		}
		_ = plan
	}
}
