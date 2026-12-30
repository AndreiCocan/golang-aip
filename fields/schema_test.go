package fields

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestKindValidAndString(t *testing.T) {
	tests := []struct {
		k     Kind
		valid bool
		str   string
	}{
		{k: Kind(0), valid: false, str: "KIND(0)"},
		{k: KindScalar, valid: true, str: "SCALAR"},
		{k: KindMessage, valid: true, str: "MESSAGE"},
		{k: KindRepeated, valid: true, str: "REPEATED"},
		{k: KindMap, valid: true, str: "MAP"},
		{k: Kind(99), valid: false, str: "KIND(99)"},
	}

	for _, tc := range tests {
		if got := tc.k.Valid(); got != tc.valid {
			t.Errorf("Kind(%d).Valid() = %v, want %v", tc.k, got, tc.valid)
		}
		if got := tc.k.String(); got != tc.str {
			t.Errorf("Kind(%d).String() = %q, want %q", tc.k, got, tc.str)
		}
	}
}

func TestNewSchemaErrors(t *testing.T) {
	tests := []struct {
		name      string
		fields    []FieldSpec
		wantCause error
	}{
		{name: "empty_schema", fields: nil, wantCause: ErrInvalidSchema},
		{name: "invalid_name_empty", fields: []FieldSpec{{Name: "", Kind: KindScalar}}, wantCause: ErrInvalidSchema},
		{name: "invalid_name_digit_start", fields: []FieldSpec{{Name: "0bad", Kind: KindScalar}}, wantCause: ErrInvalidSchema},
		{name: "invalid_name_hyphen", fields: []FieldSpec{{Name: "bad-name", Kind: KindScalar}}, wantCause: ErrInvalidSchema},
		{
			name: "duplicate_root_field",
			fields: []FieldSpec{
				{Name: "title", Kind: KindScalar},
				{Name: "title", Kind: KindScalar},
			},
			wantCause: ErrInvalidSchema,
		},
		{
			name: "duplicate_nested_field",
			fields: []FieldSpec{
				{
					Name: "author",
					Kind: KindMessage,
					Fields: []FieldSpec{
						{Name: "name", Kind: KindScalar},
						{Name: "name", Kind: KindScalar},
					},
				},
			},
			wantCause: ErrInvalidSchema,
		},
		{name: "zero_kind", fields: []FieldSpec{{Name: "title"}}, wantCause: ErrInvalidSchema},
		{
			name:      "invalid_behavior_conflict",
			fields:    []FieldSpec{{Name: "title", Kind: KindScalar, Behaviors: BehaviorRequired | BehaviorOptional}},
			wantCause: ErrInvalidBehavior,
		},
		{
			name:      "unordered_list_on_scalar",
			fields:    []FieldSpec{{Name: "title", Kind: KindScalar, Behaviors: BehaviorUnorderedList}},
			wantCause: ErrInvalidSchema,
		},
		{
			name: "identifier_nested",
			fields: []FieldSpec{
				{
					Name: "meta",
					Kind: KindMessage,
					Fields: []FieldSpec{
						{Name: "name", Kind: KindScalar, Behaviors: BehaviorIdentifier},
					},
				},
			},
			wantCause: ErrInvalidSchema,
		},
		{
			name:      "identifier_non_scalar",
			fields:    []FieldSpec{{Name: "name", Kind: KindMessage, Behaviors: BehaviorIdentifier}},
			wantCause: ErrInvalidSchema,
		},
		{
			name: "duplicate_identifier",
			fields: []FieldSpec{
				{Name: "name", Kind: KindScalar, Behaviors: BehaviorIdentifier},
				{Name: "uid", Kind: KindScalar, Behaviors: BehaviorIdentifier},
			},
			wantCause: ErrInvalidSchema,
		},
		{
			name: "scalar_with_children",
			fields: []FieldSpec{
				{
					Name:   "title",
					Kind:   KindScalar,
					Fields: []FieldSpec{{Name: "sub", Kind: KindScalar}},
				},
			},
			wantCause: ErrInvalidSchema,
		},
		{
			name:      "invalid_oneof_name",
			fields:    []FieldSpec{{Name: "a", Kind: KindScalar, OneofGroup: "bad-oneof"}},
			wantCause: ErrInvalidSchema,
		},
		{
			name:      "oneof_on_repeated",
			fields:    []FieldSpec{{Name: "tags", Kind: KindRepeated, OneofGroup: "choice"}},
			wantCause: ErrInvalidSchema,
		},
		{
			name:      "oneof_on_map",
			fields:    []FieldSpec{{Name: "labels", Kind: KindMap, OneofGroup: "choice"}},
			wantCause: ErrInvalidSchema,
		},
		{
			name:      "oneof_on_identifier",
			fields:    []FieldSpec{{Name: "name", Kind: KindScalar, Behaviors: BehaviorIdentifier, OneofGroup: "choice"}},
			wantCause: ErrInvalidSchema,
		},
		{
			name: "oneof_collides_with_field_name",
			fields: []FieldSpec{
				{Name: "choice", Kind: KindScalar},
				{Name: "option_a", Kind: KindScalar, OneofGroup: "choice"},
			},
			wantCause: ErrInvalidSchema,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, err := NewSchema(tc.fields)
			if err == nil {
				t.Fatalf("NewSchema() succeeded (%v), want error wrapping %v", s, tc.wantCause)
			}
			if !errors.Is(err, ErrInvalidSchema) {
				t.Errorf("NewSchema() err = %v, want ErrInvalidSchema", err)
			}
			if !errors.Is(err, tc.wantCause) {
				t.Errorf("NewSchema() err = %v, want %v", err, tc.wantCause)
			}
		})
	}
}

func TestMustNewSchemaPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("MustNewSchema(nil) did not panic")
		}
	}()
	MustNewSchema(nil)
}

func TestSchemaLookupWalkAndAccessors(t *testing.T) {
	s := MustNewSchema([]FieldSpec{
		{Name: "name", Kind: KindScalar, Behaviors: BehaviorIdentifier},
		{Name: "title", Kind: KindScalar, Behaviors: BehaviorRequired},
		{Name: "etag", Kind: KindScalar},
		{Name: "create_time", Kind: KindScalar, Behaviors: BehaviorOutputOnly | BehaviorImmutable},
		{Name: "secret", Kind: KindScalar, Behaviors: BehaviorInputOnly | BehaviorOptional},
		{Name: "tags", Kind: KindRepeated, Behaviors: BehaviorOptional | BehaviorUnorderedList},
		{Name: "email", Kind: KindScalar, OneofGroup: "contact"},
		{Name: "phone", Kind: KindScalar, OneofGroup: "contact"},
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
			Name:      "authors",
			Kind:      KindRepeated,
			Behaviors: BehaviorOptional,
			Fields: []FieldSpec{
				{Name: "given_name", Kind: KindScalar, Behaviors: BehaviorOptional},
			},
		},
		{
			Name:      "reviews",
			Kind:      KindMap,
			Behaviors: BehaviorOptional,
			Fields: []FieldSpec{
				{Name: "rating", Kind: KindScalar, Behaviors: BehaviorOptional},
			},
		},
	})

	if got := s.FieldCount(); got != 15 {
		t.Errorf("FieldCount() = %d, want 15", got)
	}

	etag, ok := s.ETagField()
	if !ok || !etag.IsETag() || etag.Name() != "etag" {
		t.Fatalf("ETagField() = (%v, %v), want etag", etag, ok)
	}

	idField, ok := s.IdentifierField()
	if !ok || !idField.IsIdentifier() || idField.Name() != "name" {
		t.Fatalf("IdentifierField() = (%v, %v), want name", idField, ok)
	}

	given, ok := s.Lookup("author.given_name")
	if !ok || given.Path() != "author.given_name" || !given.IsRequired() || given.Kind() != KindScalar {
		t.Fatalf("Lookup(author.given_name) = (%v, %v)", given, ok)
	}

	if _, ok := s.Lookup(""); ok {
		t.Error("Lookup(\"\") = true, want false")
	}
	if _, ok := s.Lookup("author."); ok {
		t.Error("Lookup(\"author.\") = true, want false")
	}
	if _, ok := s.Lookup("author.missing"); ok {
		t.Error("Lookup(\"author.missing\") = true, want false")
	}
	if _, ok := s.Lookup("title.sub"); ok {
		t.Error("Lookup(\"title.sub\") = true, want false")
	}

	var walked []string
	for f := range s.Walk() {
		walked = append(walked, f.Path())
		looked, found := s.Lookup(f.Path())
		if !found || looked != f {
			t.Errorf("Lookup(%q) = (%v, %v), want %v", f.Path(), looked, found, f)
		}
	}
	wantWalked := []string{
		"name", "title", "etag", "create_time", "secret", "tags",
		"email", "phone",
		"author", "author.given_name", "author.family_name",
		"authors", "authors.given_name",
		"reviews", "reviews.rating",
	}
	if diff := cmp.Diff(wantWalked, walked); diff != "" {
		t.Errorf("Walk() mismatch (-want +got):\n%s", diff)
	}

	rootNames := make([]string, 0)
	for f := range s.Fields() {
		rootNames = append(rootNames, f.Name())
	}
	if len(rootNames) != 11 {
		t.Errorf("len(Fields()) = %d, want 11", len(rootNames))
	}

	ct, _ := s.Lookup("create_time")
	if !ct.IsOutputOnly() || !ct.IsImmutable() || ct.Behaviors() != BehaviorOutputOnly|BehaviorImmutable {
		t.Errorf("create_time flags unexpected: %v", ct.Behaviors())
	}
	sec, _ := s.Lookup("secret")
	if !sec.IsInputOnly() {
		t.Error("secret.IsInputOnly() = false, want true")
	}
	tags, _ := s.Lookup("tags")
	if !tags.IsUnorderedList() {
		t.Error("tags.IsUnorderedList() = false, want true")
	}
	email, _ := s.Lookup("email")
	if email.OneofGroup() != "contact" {
		t.Errorf("email.OneofGroup() = %q, want contact", email.OneofGroup())
	}
	author, _ := s.Lookup("author")
	if !author.HasChildren() {
		t.Error("author.HasChildren() = false, want true")
	}
	childNames := make([]string, 0)
	for c := range author.Children() {
		childNames = append(childNames, c.Name())
	}
	if diff := cmp.Diff([]string{"given_name", "family_name"}, childNames); diff != "" {
		t.Errorf("author.Children() mismatch (-want +got):\n%s", diff)
	}
}

func TestSchemaLargeChildrenMapIndex(t *testing.T) {
	children := make([]FieldSpec, 12)
	for i := range children {
		children[i] = FieldSpec{Name: "f_" + string(rune('a'+i)), Kind: KindScalar}
	}
	s := MustNewSchema([]FieldSpec{
		{Name: "big", Kind: KindMessage, Fields: children},
	})
	big, ok := s.Lookup("big")
	if !ok {
		t.Fatal("Lookup(big) failed")
	}
	if f, ok := big.Child("f_k"); !ok || f.Path() != "big.f_k" {
		t.Errorf("big.Child(f_k) = (%v, %v)", f, ok)
	}
	if _, ok := big.Child("missing"); ok {
		t.Error("big.Child(missing) = true, want false")
	}
}

func TestSchemaResolvePath(t *testing.T) {
	s := MustNewSchema([]FieldSpec{
		{Name: "title", Kind: KindScalar},
		{
			Name: "author",
			Kind: KindMessage,
			Fields: []FieldSpec{
				{Name: "given_name", Kind: KindScalar},
			},
		},
		{
			Name: "authors",
			Kind: KindRepeated,
			Fields: []FieldSpec{
				{Name: "given_name", Kind: KindScalar},
			},
		},
		{Name: "labels", Kind: KindMap},
		{
			Name: "reviews",
			Kind: KindMap,
			Fields: []FieldSpec{
				{Name: "rating", Kind: KindScalar},
			},
		},
	})

	tests := []struct {
		name     string
		maskStr  string
		opts     []ParseOptions
		wantPath string
		wantOK   bool
	}{
		{name: "scalar", maskStr: "title", wantPath: "title", wantOK: true},
		{name: "nested_message", maskStr: "author.given_name", wantPath: "author.given_name", wantOK: true},
		{name: "repeated_whole", maskStr: "authors", wantPath: "authors", wantOK: true},
		{name: "repeated_wildcard_leaf", maskStr: "authors.*", opts: []ParseOptions{{AllowCollectionWildcards: true}}, wantPath: "authors", wantOK: true},
		{name: "repeated_wildcard_child", maskStr: "authors.*.given_name", opts: []ParseOptions{{AllowCollectionWildcards: true}}, wantPath: "authors.given_name", wantOK: true},
		{name: "repeated_direct_child_rejected", maskStr: "authors.given_name", wantOK: false},
		{name: "repeated_numeric_rejected", maskStr: "authors.0", opts: []ParseOptions{{AllowMapKeys: true}}, wantOK: false},
		{name: "map_scalar_key", maskStr: "labels.env", opts: []ParseOptions{{AllowMapKeys: true}}, wantPath: "labels", wantOK: true},
		{name: "map_backtick_key", maskStr: "labels.`a.b`", opts: []ParseOptions{{AllowMapKeys: true}}, wantPath: "labels", wantOK: true},
		{name: "map_message_child", maskStr: "reviews.`John Smith`.rating", opts: []ParseOptions{{AllowMapKeys: true}}, wantPath: "reviews.rating", wantOK: true},
		{name: "map_wildcard_child", maskStr: "reviews.*.rating", opts: []ParseOptions{{AllowCollectionWildcards: true}}, wantPath: "reviews.rating", wantOK: true},
		{name: "scalar_child_rejected", maskStr: "title.sub", wantOK: false},
		{name: "wildcard_root_rejected", maskStr: "*", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := MustParse(tc.maskStr, tc.opts...)
			var p Path
			for item := range m.Paths() {
				p = item
			}
			f, ok := s.ResolvePath(p)
			if ok != tc.wantOK {
				t.Fatalf("ResolvePath(%q) ok = %v, want %v (field=%v)", tc.maskStr, ok, tc.wantOK, f)
			}
			if ok && f.Path() != tc.wantPath {
				t.Errorf("ResolvePath(%q) path = %q, want %q", tc.maskStr, f.Path(), tc.wantPath)
			}
		})
	}
}

func TestSchemaAndFieldNilSafety(t *testing.T) {
	var s *Schema
	if s.CamelCaseAliases() {
		t.Error("nil Schema.CamelCaseAliases returned true")
	}
	if _, ok := s.Lookup("a"); ok {
		t.Error("nil Schema.Lookup returned true")
	}
	if _, ok := s.ResolvePath(Path{}); ok {
		t.Error("nil Schema.ResolvePath returned true")
	}
	if s.FieldCount() != 0 {
		t.Error("nil Schema.FieldCount != 0")
	}
	if _, ok := s.ETagField(); ok {
		t.Error("nil Schema.ETagField returned true")
	}
	if _, ok := s.IdentifierField(); ok {
		t.Error("nil Schema.IdentifierField returned true")
	}
	if len(slices.Collect(s.Fields())) != 0 || len(slices.Collect(s.Walk())) != 0 {
		t.Error("nil Schema iterators yielded elements")
	}

	var f *Field
	if f.Name() != "" || f.Path() != "" || f.Kind() != 0 || f.Behaviors() != BehaviorUnspecified || f.OneofGroup() != "" {
		t.Error("nil Field scalar accessors not zero")
	}
	if f.IsETag() || f.IsOutputOnly() || f.IsInputOnly() || f.IsRequired() || f.IsImmutable() || f.IsIdentifier() || f.IsUnorderedList() || f.HasChildren() {
		t.Error("nil Field bool accessors returned true")
	}
	if _, ok := f.Child("a"); ok {
		t.Error("nil Field.Child returned true")
	}
	if len(slices.Collect(f.Children())) != 0 {
		t.Error("nil Field.Children yielded elements")
	}
}

func TestSchemaCamelCaseAliases(t *testing.T) {
	specs := []FieldSpec{
		{Name: "display_name", Kind: KindScalar},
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
	}

	disabled := MustNewSchema(specs)
	if disabled.CamelCaseAliases() {
		t.Fatal("default Schema.CamelCaseAliases() = true, want false")
	}
	if _, ok := disabled.Lookup("displayName"); ok {
		t.Error("Lookup(displayName) succeeded when CamelCaseAliases is disabled")
	}
	if _, ok := disabled.Lookup("bookAuthor.givenName"); ok {
		t.Error("Lookup(bookAuthor.givenName) succeeded when CamelCaseAliases is disabled")
	}

	enabled := MustNewSchema(specs, SchemaOptions{}, SchemaOptions{CamelCaseAliases: true})
	if !enabled.CamelCaseAliases() {
		t.Fatal("enabled Schema.CamelCaseAliases() = false, want true")
	}

	for _, tc := range []struct {
		lookup   string
		wantPath string
	}{
		{lookup: "display_name", wantPath: "display_name"},
		{lookup: "displayName", wantPath: "display_name"},
		{lookup: "bookAuthor.givenName", wantPath: "book_author.given_name"},
		{lookup: "book_author.familyName", wantPath: "book_author.family_name"},
	} {
		f, ok := enabled.Lookup(tc.lookup)
		if !ok || f.Path() != tc.wantPath {
			t.Errorf("Lookup(%q) = (%v, %v), want path %q", tc.lookup, f, ok, tc.wantPath)
		}
	}

	for _, tc := range []struct {
		mask     string
		opts     []ParseOptions
		wantPath string
	}{
		{mask: "displayName", wantPath: "display_name"},
		{mask: "bookAuthor.givenName", wantPath: "book_author.given_name"},
		{mask: "coAuthors.*.givenName", opts: []ParseOptions{{AllowCollectionWildcards: true}}, wantPath: "co_authors.given_name"},
		{mask: "userReviews.`John Smith`.starRating", opts: []ParseOptions{{AllowMapKeys: true}}, wantPath: "user_reviews.star_rating"},
	} {
		m := MustParse(tc.mask, tc.opts...)
		var p Path
		for item := range m.Paths() {
			p = item
		}
		f, ok := enabled.ResolvePath(p)
		if !ok || f.Path() != tc.wantPath {
			t.Errorf("ResolvePath(%q) = (%v, %v), want path %q", tc.mask, f, ok, tc.wantPath)
		}
	}

	t.Run("collisions", func(t *testing.T) {
		cases := []struct {
			name   string
			fields []FieldSpec
		}{
			{
				name: "alias_collides_with_sibling_field",
				fields: []FieldSpec{
					{Name: "display_name", Kind: KindScalar},
					{Name: "displayName", Kind: KindScalar},
				},
			},
			{
				name: "alias_collides_with_another_alias",
				fields: []FieldSpec{
					{Name: "a_b", Kind: KindScalar},
					{Name: "a__b", Kind: KindScalar},
				},
			},
			{
				name: "nested_alias_collision",
				fields: []FieldSpec{
					{
						Name: "author",
						Kind: KindMessage,
						Fields: []FieldSpec{
							{Name: "given_name", Kind: KindScalar},
							{Name: "givenName", Kind: KindScalar},
						},
					},
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := NewSchema(tc.fields, SchemaOptions{CamelCaseAliases: true}); !errors.Is(err, ErrInvalidSchema) {
					t.Errorf("NewSchema(%s) error = %v, want %v", tc.name, err, ErrInvalidSchema)
				}
			})
		}
	})
}
