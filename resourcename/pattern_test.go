package resourcename

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func TestCompileValidAndMetadata(t *testing.T) {
	tests := []struct {
		name           string
		raw            string
		opts           []PatternOptions
		wantSkeleton   string
		wantCollection string
		wantSingleton  bool
		wantTermSlash  bool
		wantComplex    bool
		wantParent     string
		wantVars       []string
	}{
		{
			name:           "top-level collection",
			raw:            "books/{book}",
			wantSkeleton:   "books/*",
			wantCollection: "books",
			wantVars:       []string{"book"},
		},
		{
			name:           "nested collection with zero options",
			raw:            "projects/{project}/shelves/{shelf}/books/{book}",
			opts:           []PatternOptions{{}},
			wantSkeleton:   "projects/*/shelves/*/books/*",
			wantCollection: "books",
			wantParent:     "projects/{project}/shelves/{shelf}",
			wantVars:       []string{"project", "shelf", "book"},
		},
		{
			name:          "singleton",
			raw:           "users/{user}/settings",
			wantSkeleton:  "users/*/settings",
			wantSingleton: true,
			wantParent:    "users/{user}",
			wantVars:      []string{"user"},
		},
		{
			name:          "nested singleton",
			raw:           "users/{user}/settings/profile",
			wantSkeleton:  "users/*/settings/profile",
			wantSingleton: true,
			wantParent:    "users/{user}/settings",
			wantVars:      []string{"user"},
		},
		{
			name:           "collection under singleton",
			raw:            "users/{user}/settings/rules/{rule}",
			wantSkeleton:   "users/*/settings/rules/*",
			wantCollection: "rules",
			wantParent:     "users/{user}/settings",
			wantVars:       []string{"user", "rule"},
		},
		{
			name:           "terminal slash",
			raw:            "buckets/{bucket}/objects/{object}",
			opts:           []PatternOptions{{AllowTerminalSlash: true}},
			wantSkeleton:   "buckets/*/objects/*",
			wantCollection: "objects",
			wantTermSlash:  true,
			wantParent:     "buckets/{bucket}",
			wantVars:       []string{"bucket", "object"},
		},
		{
			name:           "complex segments all separators",
			raw:            "items/{item_a}_{item_b}~{item_c}/parts/{part_a}-{part_b}.{part_c}",
			opts:           []PatternOptions{{AllowComplexSegments: true}},
			wantSkeleton:   "items/*/parts/*",
			wantCollection: "parts",
			wantComplex:    true,
			wantParent:     "items/{item_a}_{item_b}~{item_c}",
			wantVars:       []string{"item_a", "item_b", "item_c", "part_a", "part_b", "part_c"},
		},
		{
			name:           "non-strict variable names",
			raw:            "books/{book_id}/pages/{a}/notes/{noteId}",
			opts:           []PatternOptions{{DisableStrictVariableNames: true}},
			wantSkeleton:   "books/*/pages/*/notes/*",
			wantCollection: "notes",
			wantParent:     "books/{book_id}/pages/{a}",
			wantVars:       []string{"book_id", "a", "noteId"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := MustCompile(tc.raw, tc.opts...)
			if p.String() != tc.raw || p.Skeleton() != tc.wantSkeleton || p.Collection() != tc.wantCollection ||
				p.IsSingleton() != tc.wantSingleton || p.AllowsTerminalSlash() != tc.wantTermSlash ||
				p.HasComplexSegments() != tc.wantComplex || p.VarCount() != len(tc.wantVars) ||
				p.HasParent() != (tc.wantParent != "") {
				t.Fatalf("metadata mismatch for %q: skel=%q coll=%q sing=%v slash=%v complex=%v vars=%d parent=%v",
					p.String(), p.Skeleton(), p.Collection(), p.IsSingleton(), p.AllowsTerminalSlash(), p.HasComplexSegments(), p.VarCount(), p.Parent())
			}
			if tc.wantParent != "" && p.Parent().String() != tc.wantParent {
				t.Errorf("Parent() = %q, want %q", p.Parent().String(), tc.wantParent)
			}
			if tc.wantTermSlash && p.Parent().AllowsTerminalSlash() {
				t.Error("Parent() must not inherit AllowsTerminalSlash")
			}
			if diff := cmp.Diff(tc.wantVars, slices.Collect(p.Variables())); diff != "" {
				t.Errorf("Variables() mismatch (-want +got):\n%s", diff)
			}
			for _, v := range tc.wantVars {
				if !p.HasVariable(v) {
					t.Errorf("HasVariable(%q) = false, want true", v)
				}
			}
			if p.HasVariable("missing") {
				t.Error("HasVariable(missing) = true, want false")
			}
		})
	}

	p := MustCompile("a/{aa}/b/{bb}/c/{cc}")
	var got []string
	for v := range p.Variables() {
		got = append(got, v)
		break
	}
	if diff := cmp.Diff([]string{"aa"}, got); diff != "" {
		t.Errorf("early break Variables() mismatch:\n%s", diff)
	}
}

func TestCompileInvalidAndOptions(t *testing.T) {
	invalidPatterns := []struct {
		name string
		raw  string
		opts []PatternOptions
	}{
		{"empty", "", nil},
		{"leading slash", "/books/{book}", nil},
		{"trailing slash", "books/{book}/", nil},
		{"single segment", "books", nil},
		{"empty segment", "books//{book}", nil},
		{"starts with var", "{book}/pages/{page}", nil},
		{"singleton without parent", "users/settings", nil},
		{"adjacent vars", "books/{book}/{page}", nil},
		{"invalid collection uppercase", "Books/{book}", nil},
		{"invalid collection snake", "book_items/{book}", nil},
		{"duplicate collection", "books/{book}/books/{sub}", nil},
		{"unclosed brace", "books/{book", nil},
		{"partial var prefix", "books/x{book}", nil},
		{"partial var suffix", "books/{book}x", nil},
		{"empty var", "books/{}", nil},
		{"strict 1-char var", "books/{b}", nil},
		{"strict _id suffix", "books/{book_id}", nil},
		{"strict camelCase var", "books/{bookId}", nil},
		{"strict double underscore", "books/{my__book}", nil},
		{"duplicate var", "books/{book}/pages/{book}", nil},
		{"complex without opt", "items/{aa}~{bb}", nil},
		{"complex invalid sep", "items/{aa}+{bb}", []PatternOptions{{AllowComplexSegments: true}}},
		{"complex trailing sep", "items/{aa}~", []PatternOptions{{AllowComplexSegments: true}}},
		{"complex missing brace", "items/{aa}~bb}", []PatternOptions{{AllowComplexSegments: true}}},
		{"non-strict leading digit", "books/{1book}", []PatternOptions{{DisableStrictVariableNames: true}}},
		{"non-strict trailing underscore", "books/{book_}", []PatternOptions{{DisableStrictVariableNames: true}}},
		{"non-strict bad char", "books/{book-1}", []PatternOptions{{DisableStrictVariableNames: true}}},
	}
	for _, tc := range invalidPatterns {
		t.Run("pattern/"+tc.name, func(t *testing.T) {
			p, err := Compile(tc.raw, tc.opts...)
			if p != nil || !errors.Is(err, ErrInvalidPattern) {
				t.Errorf("Compile(%q) = (%v, %v), want nil and ErrInvalidPattern", tc.raw, p, err)
			}
		})
	}

	v := MustNewIDValidator()
	invalidOpts := []struct {
		name string
		raw  string
		opts []PatternOptions
	}{
		{"multiple opts", "books/{book}", []PatternOptions{{}, {}}},
		{"bad field", "books/{book}", []PatternOptions{{Field: "   "}}},
		{"bad domain", "books/{book}", []PatternOptions{{ErrorDomain: "bad domain"}}},
		{"empty var validator name", "books/{book}", []PatternOptions{{VariableValidators: map[string]*IDValidator{"": v}}}},
		{"nil var validator", "books/{book}", []PatternOptions{{VariableValidators: map[string]*IDValidator{"book": nil}}}},
		{"unknown var validator", "books/{book}", []PatternOptions{{VariableValidators: map[string]*IDValidator{"shelf": v}}}},
		{"DisableIDValidation + default validator", "books/{book}", []PatternOptions{{DisableIDValidation: true, IDValidator: v}}},
		{"DisableIDValidation + var validator", "books/{book}", []PatternOptions{{DisableIDValidation: true, VariableValidators: map[string]*IDValidator{"book": v}}}},
		{"terminal slash on singleton", "users/{user}/settings", []PatternOptions{{AllowTerminalSlash: true}}},
		{"terminal slash on complex", "items/{aa}~{bb}", []PatternOptions{{AllowComplexSegments: true, AllowTerminalSlash: true}}},
		{"alias empty var", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"": {"latest"}}}}},
		{"alias empty slice", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"book": {}}}}},
		{"alias empty value", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"book": {""}}}}},
		{"alias wildcard", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"book": {WildcardID}}}}},
		{"alias invalid UTF-8", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"book": {"\xff"}}}}},
		{"alias NFD", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"book": {"cafe\u0301"}}}}},
		{"alias slash", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"book": {"a/b"}}}}},
		{"alias dot", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"book": {"."}}}}},
		{"alias space", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"book": {"a b"}}}}},
		{"alias query", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"book": {"a?b"}}}}},
		{"alias unknown var", "books/{book}", []PatternOptions{{Aliases: map[string][]string{"shelf": {"latest"}}}}},
		{"alias on complex var", "items/{aa}~{bb}", []PatternOptions{{AllowComplexSegments: true, Aliases: map[string][]string{"aa": {"latest"}}}}},
	}
	for _, tc := range invalidOpts {
		t.Run("option/"+tc.name, func(t *testing.T) {
			p, err := Compile(tc.raw, tc.opts...)
			if p != nil || !errors.Is(err, ErrInvalidOption) {
				t.Errorf("Compile(%q) = (%v, %v), want nil and ErrInvalidOption", tc.raw, p, err)
			}
			if _, ok := aipstatus.FromError(err); ok {
				t.Errorf("option error must not be *aipstatus.Error: %v", err)
			}
		})
	}

	t.Run("deterministic sorted map validation", func(t *testing.T) {
		var firstErr string
		for range 16 {
			_, err := Compile("books/{book}", PatternOptions{
				VariableValidators: map[string]*IDValidator{
					"zeta":  v,
					"alpha": nil,
					"beta":  nil,
				},
			})
			if firstErr == "" {
				firstErr = err.Error()
			} else if err.Error() != firstErr {
				t.Fatalf("non-deterministic VariableValidators error: %q vs %q", err.Error(), firstErr)
			}
		}

		firstErr = ""
		for range 16 {
			_, err := Compile("books/{book}", PatternOptions{
				Aliases: map[string][]string{
					"zeta":  {"latest"},
					"alpha": {"me"},
					"beta":  {"cur"},
				},
			})
			if firstErr == "" {
				firstErr = err.Error()
			} else if err.Error() != firstErr {
				t.Fatalf("non-deterministic Aliases error: %q vs %q", err.Error(), firstErr)
			}
		}
	})

	assertPanicsWithError(t, ErrInvalidPattern, func() { _ = MustCompile("bad") })
}

func TestPatternNilAndZeroReceiver(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    *Pattern
	}{
		{"nil", nil},
		{"zero", &Pattern{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.p
			if p.String() != "" || p.Skeleton() != "" || p.IsSingleton() || p.AllowsTerminalSlash() ||
				p.HasComplexSegments() || p.HasParent() || p.Parent() != nil || p.Collection() != "" ||
				p.VarCount() != 0 || p.HasVariable("x") || len(slices.Collect(p.Variables())) != 0 || p.Match("books/a") {
				t.Fatalf("%s *Pattern accessors/Match returned non-zero values", tc.name)
			}
			if _, err := p.Parse("books/a"); !errors.Is(err, ErrInvalidPattern) {
				t.Errorf("%s.Parse() = %v, want ErrInvalidPattern", tc.name, err)
			}
			if _, err := p.Format(); !errors.Is(err, ErrInvalidPattern) {
				t.Errorf("%s.Format() = %v, want ErrInvalidPattern", tc.name, err)
			}
			if _, err := p.Format("a"); !errors.Is(err, ErrInvalidPattern) {
				t.Errorf("%s.Format(a) = %v, want ErrInvalidPattern", tc.name, err)
			}
			if _, err := p.FormatFull("library.example.com"); !errors.Is(err, ErrInvalidPattern) {
				t.Errorf("%s.FormatFull() = %v, want ErrInvalidPattern", tc.name, err)
			}
			if _, err := p.FormatFull("library.example.com", "a"); !errors.Is(err, ErrInvalidPattern) {
				t.Errorf("%s.FormatFull(a) = %v, want ErrInvalidPattern", tc.name, err)
			}
			if _, err := p.FormatMap(nil); !errors.Is(err, ErrInvalidPattern) {
				t.Errorf("%s.FormatMap(nil) = %v, want ErrInvalidPattern", tc.name, err)
			}
			if _, err := p.FormatMap(map[string]string{"book": "a"}); !errors.Is(err, ErrInvalidPattern) {
				t.Errorf("%s.FormatMap(map) = %v, want ErrInvalidPattern", tc.name, err)
			}
		})
	}
}

func TestPatternParseAndMatch(t *testing.T) {
	p := MustCompile("projects/{project}/books/{book}", PatternOptions{
		Aliases: map[string][]string{"project": {"default", "default"}},
	})
	singleton := MustCompile("users/{user}/settings")
	top := MustCompile("books/{book}")
	slash := MustCompile("buckets/{bucket}/objects/{object}", PatternOptions{
		AllowTerminalSlash: true,
		IDValidator:        MustNewIDValidator(IDOptions{AllowLeadingDigit: true, ExtraChars: "."}),
	})
	slashUnrestricted := MustCompile("buckets/{bucket}/objects/{object}", PatternOptions{
		AllowTerminalSlash:  true,
		DisableIDValidation: true,
	})
	complex2 := MustCompile("items/{item_a}-{item_b}", PatternOptions{AllowComplexSegments: true})
	complex3 := MustCompile("items/{item_a}_{item_b}~{item_c}", PatternOptions{
		AllowComplexSegments: true,
		DisableIDValidation:  true,
	})
	unicodePat := MustCompile("books/{book}", PatternOptions{
		IDValidator: MustNewIDValidator(IDOptions{AllowUnicode: true}),
	})
	customFieldPat := MustCompile("books/{book}", PatternOptions{
		Field:       "pattern_field",
		ErrorDomain: "pattern.example.com",
	})

	valid := []struct {
		name      string
		pat       *Pattern
		raw       string
		opts      []ParseOptions
		wantVars  map[string]string
		wantFull  bool
		wantSvc   string
		wantRel   string
		wantCanon bool
	}{
		{
			name:      "relative basic",
			pat:       p,
			raw:       "projects/123-proj/books/les-miserables",
			wantVars:  map[string]string{"project": "123-proj", "book": "les-miserables"},
			wantRel:   "projects/123-proj/books/les-miserables",
			wantCanon: true,
		},
		{
			name:      "full name with service",
			pat:       p,
			raw:       "//library.example.com/projects/p1/books/b1",
			opts:      []ParseOptions{{AllowFullName: true, Service: "library.example.com"}},
			wantVars:  map[string]string{"project": "p1", "book": "b1"},
			wantFull:  true,
			wantSvc:   "library.example.com",
			wantRel:   "projects/p1/books/b1",
			wantCanon: true,
		},
		{
			name:      "require full name",
			pat:       p,
			raw:       "//library.example.com/projects/p1/books/b1",
			opts:      []ParseOptions{{RequireFullName: true}},
			wantVars:  map[string]string{"project": "p1", "book": "b1"},
			wantFull:  true,
			wantSvc:   "library.example.com",
			wantRel:   "projects/p1/books/b1",
			wantCanon: true,
		},
		{
			name:      "alias accepted non-canonical",
			pat:       p,
			raw:       "projects/default/books/b1",
			wantVars:  map[string]string{"project": "default", "book": "b1"},
			wantRel:   "projects/default/books/b1",
			wantCanon: false,
		},
		{
			name:      "parent wildcard",
			pat:       p,
			raw:       "projects/-/books/b1",
			opts:      []ParseOptions{{AllowParentWildcards: true}},
			wantVars:  map[string]string{"project": "-", "book": "b1"},
			wantRel:   "projects/-/books/b1",
			wantCanon: false,
		},
		{
			name:      "all wildcards",
			pat:       p,
			raw:       "projects/-/books/-",
			opts:      []ParseOptions{{AllowWildcards: true}},
			wantVars:  map[string]string{"project": "-", "book": "-"},
			wantRel:   "projects/-/books/-",
			wantCanon: false,
		},
		{
			name:      "wildcard variables specific",
			pat:       p,
			raw:       "projects/p1/books/-",
			opts:      []ParseOptions{{WildcardVariables: []string{"book"}}},
			wantVars:  map[string]string{"project": "p1", "book": "-"},
			wantRel:   "projects/p1/books/-",
			wantCanon: false,
		},
		{
			name:      "singleton parent wildcard",
			pat:       singleton,
			raw:       "users/-/settings",
			opts:      []ParseOptions{{AllowParentWildcards: true}},
			wantVars:  map[string]string{"user": "-"},
			wantRel:   "users/-/settings",
			wantCanon: false,
		},
		{
			name:      "terminal slash",
			pat:       slash,
			raw:       "buckets/my-bucket/objects/dir/sub/file.txt",
			wantVars:  map[string]string{"bucket": "my-bucket", "object": "dir/sub/file.txt"},
			wantRel:   "buckets/my-bucket/objects/dir/sub/file.txt",
			wantCanon: true,
		},
		{
			name:      "terminal slash unrestricted",
			pat:       slashUnrestricted,
			raw:       "buckets/b_1/objects/a/b:c/d.txt",
			wantVars:  map[string]string{"bucket": "b_1", "object": "a/b:c/d.txt"},
			wantRel:   "buckets/b_1/objects/a/b:c/d.txt",
			wantCanon: true,
		},
		{
			name:      "complex 2-var hyphen sep",
			pat:       complex2,
			raw:       "items/foo-bar",
			wantVars:  map[string]string{"item_a": "foo", "item_b": "bar"},
			wantRel:   "items/foo-bar",
			wantCanon: true,
		},
		{
			name:      "complex 3-var mixed sep bijection",
			pat:       complex3,
			raw:       "items/x~1_y_2~z_3",
			wantVars:  map[string]string{"item_a": "x~1", "item_b": "y_2", "item_c": "z_3"},
			wantRel:   "items/x~1_y_2~z_3",
			wantCanon: true,
		},
		{
			name:      "unicode NFC",
			pat:       unicodePat,
			raw:       "books/caf\u00e9",
			wantVars:  map[string]string{"book": "caf\u00e9"},
			wantRel:   "books/caf\u00e9",
			wantCanon: true,
		},
	}

	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if !tc.pat.Match(tc.raw, tc.opts...) {
				t.Fatalf("Match(%q) = false, want true", tc.raw)
			}
			got, err := tc.pat.Parse(tc.raw, tc.opts...)
			if err != nil {
				t.Fatalf("Parse(%q) unexpected error: %v", tc.raw, err)
			}
			if got.IsFull() != tc.wantFull || got.Service() != tc.wantSvc || got.Relative() != tc.wantRel || got.IsCanonical() != tc.wantCanon {
				t.Errorf("got (full=%v, svc=%q, rel=%q, canon=%v), want (%v, %q, %q, %v)",
					got.IsFull(), got.Service(), got.Relative(), got.IsCanonical(), tc.wantFull, tc.wantSvc, tc.wantRel, tc.wantCanon)
			}
			for k, wantV := range tc.wantVars {
				if v, ok := got.Get(k); !ok || v != wantV {
					t.Errorf("Get(%q) = (%q, %v), want (%q, true)", k, v, ok, wantV)
				}
			}
		})
	}

	invalid := []struct {
		name         string
		pat          *Pattern
		raw          string
		opts         []ParseOptions
		wantSentinel error
		wantReason   string
		wantMetadata map[string]string
		wantDomain   string
		wantField    string
	}{
		{
			name:         "empty",
			pat:          p,
			raw:          "",
			wantSentinel: ErrNameEmpty,
			wantReason:   ReasonNameEmpty,
		},
		{
			name:         "invalid UTF-8",
			pat:          p,
			raw:          "projects/p1/books/\xff",
			wantSentinel: ErrInvalidUTF8,
			wantReason:   ReasonInvalidUTF8,
		},
		{
			name:         "NFD rejected as NameNotNFC",
			pat:          unicodePat,
			raw:          "books/cafe\u0301",
			wantSentinel: ErrNameNotNFC,
			wantReason:   ReasonNameNotNFC,
		},
		{
			name:         "full name not allowed",
			pat:          p,
			raw:          "//library.example.com/projects/p1/books/b1",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintFullNameNotAllow},
		},
		{
			name:         "full name required",
			pat:          p,
			raw:          "projects/p1/books/b1",
			opts:         []ParseOptions{{RequireFullName: true}},
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintFullNameRequired},
		},
		{
			name:         "full name invalid structure",
			pat:          p,
			raw:          "//library.example.com",
			opts:         []ParseOptions{{AllowFullName: true}},
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintInvalidFullName},
		},
		{
			name:         "full name empty relative",
			pat:          p,
			raw:          "//library.example.com/",
			opts:         []ParseOptions{{AllowFullName: true}},
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintInvalidFullName},
		},
		{
			name:         "full name leading slash on relative",
			pat:          p,
			raw:          "//library.example.com//projects/p1/books/b1",
			opts:         []ParseOptions{{AllowFullName: true}},
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingSlash},
		},
		{
			name:         "full name invalid service",
			pat:          p,
			raw:          "//BAD.COM/projects/p1/books/b1",
			opts:         []ParseOptions{{AllowFullName: true}},
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintInvalidService},
		},
		{
			name:         "full name service mismatch",
			pat:          p,
			raw:          "//other.example.com/projects/p1/books/b1",
			opts:         []ParseOptions{{AllowFullName: true, Service: "library.example.com"}},
			wantSentinel: ErrServiceMismatch,
			wantReason:   ReasonNameServiceMismatch,
			wantMetadata: map[string]string{"service": "other.example.com", "expectedService": "library.example.com"},
		},
		{
			name:         "URI scheme rejected",
			pat:          p,
			raw:          "https://library.example.com/projects/p1/books/b1",
			opts:         []ParseOptions{{AllowFullName: true}},
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintSchemeNotAllowed},
		},
		{
			name:         "leading slash",
			pat:          p,
			raw:          "/projects/p1/books/b1",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLeadingSlash},
		},
		{
			name:         "trailing slash",
			pat:          p,
			raw:          "projects/p1/books/b1/",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintTrailingSlash},
		},
		{
			name:         "empty segment",
			pat:          p,
			raw:          "projects/p1//books/b1",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintEmptySegment},
		},
		{
			name:         "pattern mismatch literal",
			pat:          p,
			raw:          "orgs/p1/books/b1",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintPatternMismatch},
		},
		{
			name:         "pattern mismatch extra segments",
			pat:          p,
			raw:          "projects/p1/books/b1/pages/1",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintPatternMismatch},
		},
		{
			name:         "wildcard disallowed by default",
			pat:          p,
			raw:          "projects/-/books/b1",
			wantSentinel: ErrWildcardNotAllowed,
			wantReason:   ReasonWildcardNotAllowed,
			wantMetadata: map[string]string{"variable": "project"},
		},
		{
			name:         "terminal wildcard disallowed with parent wildcards",
			pat:          p,
			raw:          "projects/p1/books/-",
			opts:         []ParseOptions{{AllowParentWildcards: true}},
			wantSentinel: ErrWildcardNotAllowed,
			wantReason:   ReasonWildcardNotAllowed,
			wantMetadata: map[string]string{"variable": "book"},
		},
		{
			name:         "top-level wildcard disallowed with parent wildcards",
			pat:          top,
			raw:          "books/-",
			opts:         []ParseOptions{{AllowParentWildcards: true}},
			wantSentinel: ErrWildcardNotAllowed,
			wantReason:   ReasonWildcardNotAllowed,
			wantMetadata: map[string]string{"variable": "book"},
		},
		{
			name:         "complex missing sep",
			pat:          complex2,
			raw:          "items/foobar",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintComplexMismatch},
		},
		{
			name:         "complex empty left",
			pat:          complex2,
			raw:          "items/-bar",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintComplexMismatch},
		},
		{
			name:         "complex empty right",
			pat:          complex2,
			raw:          "items/foo-",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintComplexMismatch},
		},
		{
			name:         "complex extra separator",
			pat:          complex2,
			raw:          "items/foo-bar-baz",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintComplexSeparator},
		},
		{
			name:         "complex wildcard rejected even with AllowWildcards",
			pat:          complex3,
			raw:          "items/-_b~c",
			opts:         []ParseOptions{{AllowWildcards: true}},
			wantSentinel: ErrWildcardNotAllowed,
			wantReason:   ReasonWildcardNotAllowed,
			wantMetadata: map[string]string{"variable": "item_a"},
		},
		{
			name:         "unrestricted rejects dot segment",
			pat:          slashUnrestricted,
			raw:          "buckets/b1/objects/a/../c",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDotSegment},
		},
		{
			name:         "unrestricted rejects query char",
			pat:          slashUnrestricted,
			raw:          "buckets/b1/objects/a?b",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintDisallowedCharacter},
		},
		{
			name:         "unrestricted rejects unicode space",
			pat:          slashUnrestricted,
			raw:          "buckets/b1/objects/a\u00a0b",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintWhitespaceNotAllowed},
		},
		{
			name:         "unrestricted rejects unicode control",
			pat:          slashUnrestricted,
			raw:          "buckets/b1/objects/a\u0080b",
			wantSentinel: ErrNameInvalidFormat,
			wantReason:   ReasonNameInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintControlCharacter},
		},
		{
			name:         "pattern field/domain used by default",
			pat:          customFieldPat,
			raw:          "books/INVALID",
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLowercaseOnly},
			wantDomain:   "pattern.example.com",
			wantField:    "pattern_field",
		},
		{
			name:         "call-site field/domain overrides pattern",
			pat:          customFieldPat,
			raw:          "books/INVALID",
			opts:         []ParseOptions{{Field: "call_field", ErrorDomain: "call.example.com"}},
			wantSentinel: ErrIDInvalidFormat,
			wantReason:   ReasonIDInvalidFormat,
			wantMetadata: map[string]string{"constraint": constraintLowercaseOnly},
			wantDomain:   "call.example.com",
			wantField:    "call_field",
		},
	}

	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if tc.pat.Match(tc.raw, tc.opts...) {
				t.Errorf("Match(%q) = true, want false", tc.raw)
			}
			_, err := tc.pat.Parse(tc.raw, tc.opts...)
			domain := tc.wantDomain
			if domain == "" {
				domain = DefaultErrorDomain
			}
			assertIDError(t, err, tc.wantSentinel, domain, tc.wantReason, tc.wantMetadata, tc.wantField)
		})
	}

	badOpts := []struct {
		name string
		pat  *Pattern
		opts []ParseOptions
	}{
		{"multiple opts", p, []ParseOptions{{}, {}}},
		{"Service without full name", p, []ParseOptions{{Service: "library.example.com"}}},
		{"invalid service", p, []ParseOptions{{AllowFullName: true, Service: "bad"}}},
		{"empty wildcard var element", p, []ParseOptions{{WildcardVariables: []string{""}}}},
		{"unknown wildcard var", p, []ParseOptions{{WildcardVariables: []string{"missing"}}}},
		{"complex wildcard var", complex2, []ParseOptions{{WildcardVariables: []string{"item_a"}}}},
		{"bad field", p, []ParseOptions{{Field: "   "}}},
		{"bad domain", p, []ParseOptions{{ErrorDomain: "bad domain"}}},
	}
	for _, tc := range badOpts {
		t.Run("badopt/"+tc.name, func(t *testing.T) {
			if tc.pat.Match("projects/p1/books/b1", tc.opts...) {
				t.Error("Match() = true for invalid option, want false")
			}
			_, err := tc.pat.Parse("projects/p1/books/b1", tc.opts...)
			if !errors.Is(err, ErrInvalidOption) {
				t.Errorf("Parse() = %v, want ErrInvalidOption", err)
			}
		})
	}
}

func TestPatternFormatAndBijection(t *testing.T) {
	p := MustCompile("projects/{project}/books/{book}", PatternOptions{
		Aliases:            map[string][]string{"project": {"default"}},
		VariableValidators: map[string]*IDValidator{"book": MustNewIDValidator(IDOptions{MinLength: 2})},
	})
	singleton := MustCompile("users/{user}/settings")
	complex3 := MustCompile("items/{item_a}_{item_b}~{item_c}", PatternOptions{
		AllowComplexSegments: true,
		DisableIDValidation:  true,
	})
	slash := MustCompile("buckets/{bucket}/objects/{object}", PatternOptions{
		AllowTerminalSlash:  true,
		DisableIDValidation: true,
	})

	got, err := p.Format("p1", "book-1")
	if err != nil || got != "projects/p1/books/book-1" {
		t.Fatalf("Format() = (%q, %v)", got, err)
	}
	got, err = p.FormatFull("library.example.com", "p1", "book-1")
	if err != nil || got != "//library.example.com/projects/p1/books/book-1" {
		t.Fatalf("FormatFull() = (%q, %v)", got, err)
	}
	got, err = singleton.Format("u1")
	if err != nil || got != "users/u1/settings" {
		t.Fatalf("singleton.Format() = (%q, %v)", got, err)
	}

	c3, err := complex3.Format("x~1", "y_2", "z_3")
	if err != nil || c3 != "items/x~1_y_2~z_3" {
		t.Fatalf("complex3.Format() = (%q, %v)", c3, err)
	}
	parsedC3, err := complex3.Parse(c3)
	if err != nil {
		t.Fatalf("complex3.Parse(%q) error: %v", c3, err)
	}
	var a, b, c string
	if err := parsedC3.Scan(&a, &b, &c); err != nil || a != "x~1" || b != "y_2" || c != "z_3" {
		t.Fatalf("complex3 round-trip = (%q, %q, %q, %v)", a, b, c, err)
	}
	for _, bad := range [][3]string{{"x_1", "y", "z"}, {"x", "y~1", "z"}, {"x", "y", "z~1"}} {
		_, err := complex3.Format(bad[0], bad[1], bad[2])
		assertIDError(t, err, ErrNameInvalidFormat, DefaultErrorDomain, ReasonNameInvalidFormat, map[string]string{"constraint": constraintComplexSeparator}, "")
	}

	for _, tc := range []struct {
		name string
		val  string
		want string
	}{
		{"leading slash", "/a/b", constraintLeadingSlash},
		{"trailing slash", "a/b/", constraintTrailingSlash},
		{"empty segment", "a//b", constraintEmptySegment},
		{"dot segment", "a/./b", constraintDotSegment},
		{"empty", "", constraintEmptyVariable},
	} {
		_, err := slash.Format("b1", tc.val)
		assertIDError(t, err, ErrNameInvalidFormat, DefaultErrorDomain, ReasonNameInvalidFormat, map[string]string{"constraint": tc.want}, "")
	}

	if _, err := p.Format("p1"); !errors.Is(err, ErrVariableMismatch) {
		t.Errorf("wrong count Format() = %v, want ErrVariableMismatch", err)
	}
	if _, err := p.FormatFull("library.example.com", "p1"); !errors.Is(err, ErrVariableMismatch) {
		t.Errorf("wrong count FormatFull() = %v, want ErrVariableMismatch", err)
	}
	assertIDError(t, func() error { _, e := p.Format("-", "book-1"); return e }(),
		ErrNonCanonical, DefaultErrorDomain, ReasonNameNonCanonical, map[string]string{"variable": "project", "kind": "wildcard"}, "")
	assertIDError(t, func() error { _, e := p.FormatFull("library.example.com", "default", "book-1"); return e }(),
		ErrNonCanonical, DefaultErrorDomain, ReasonNameNonCanonical, map[string]string{"variable": "project", "kind": "alias"}, "")
	assertIDError(t, func() error { _, e := p.FormatFull("bad", "p1", "book-1"); return e }(),
		ErrNameInvalidFormat, DefaultErrorDomain, ReasonNameInvalidFormat, map[string]string{"constraint": constraintInvalidService}, "")
	assertIDError(t, func() error { _, e := p.FormatFull("\xff", "p1", "book-1"); return e }(),
		ErrInvalidUTF8, DefaultErrorDomain, ReasonInvalidUTF8, nil, "")
	assertIDError(t, func() error { _, e := p.Format("\xff", "book-1"); return e }(),
		ErrInvalidUTF8, DefaultErrorDomain, ReasonInvalidUTF8, nil, "")
	assertIDError(t, func() error { _, e := p.Format("", "book-1"); return e }(),
		ErrIDEmpty, DefaultErrorDomain, ReasonIDEmpty, nil, "")
	assertIDError(t, func() error { _, e := p.Format("cafe\u0301", "book-1"); return e }(),
		ErrNameNotNFC, DefaultErrorDomain, ReasonNameNotNFC, nil, "")
	assertIDError(t, func() error { _, e := p.Format("p1", "a"); return e }(),
		ErrIDTooShort, DefaultErrorDomain, ReasonIDTooShort, map[string]string{"length": "1", "minLength": "2"}, "")

	got, err = p.FormatMap(
		map[string]string{"project": "-", "book": "book-1"},
		FormatOptions{AllowParentWildcards: true, FullName: true, Service: "library.example.com"},
	)
	if err != nil || got != "//library.example.com/projects/-/books/book-1" {
		t.Fatalf("FormatMap(parent wildcard + full) = (%q, %v)", got, err)
	}
	got, err = p.FormatMap(map[string]string{"project": "-", "book": "-"}, FormatOptions{AllowWildcards: true})
	if err != nil || got != "projects/-/books/-" {
		t.Fatalf("FormatMap(wildcards) = (%q, %v)", got, err)
	}
	assertIDError(t, func() error { _, e := p.FormatMap(map[string]string{"project": "-", "book": "book-1"}); return e }(),
		ErrWildcardNotAllowed, DefaultErrorDomain, ReasonWildcardNotAllowed, map[string]string{"variable": "project"}, "")
	assertIDError(t, func() error { _, e := p.FormatMap(map[string]string{"project": "default", "book": "book-1"}); return e }(),
		ErrNonCanonical, DefaultErrorDomain, ReasonNameNonCanonical, map[string]string{"variable": "project", "kind": "alias"}, "")
	assertIDError(t, func() error {
		_, e := complex3.FormatMap(map[string]string{"item_a": "-", "item_b": "b", "item_c": "c"}, FormatOptions{AllowWildcards: true})
		return e
	}(), ErrWildcardNotAllowed, DefaultErrorDomain, ReasonWildcardNotAllowed, map[string]string{"variable": "item_a"}, "")

	for _, badMap := range []map[string]string{
		{"project": "p1"},
		{"project": "p1", "other": "x"},
		{"project": "p1", "book": "book-1", "extra": "x"},
	} {
		if _, err := p.FormatMap(badMap); !errors.Is(err, ErrVariableMismatch) {
			t.Errorf("FormatMap(%v) = %v, want ErrVariableMismatch", badMap, err)
		}
	}
	for _, badOpt := range [][]FormatOptions{
		{{}, {}},
		{{FullName: true}},
		{{Service: "library.example.com"}},
		{{FullName: true, Service: "bad"}},
		{{WildcardVariables: []string{"unknown"}}},
		{{WildcardVariables: []string{""}}},
		{{Field: "  "}},
		{{ErrorDomain: "bad domain"}},
	} {
		if _, err := p.FormatMap(map[string]string{"project": "p1", "book": "book-1"}, badOpt...); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("FormatMap(%+v) = %v, want ErrInvalidOption", badOpt, err)
		}
	}
}

func TestPatternOverflowVarsAndConcurrency(t *testing.T) {
	var parts []string
	var rawParts []string
	var varNames []string
	valsMap := make(map[string]string, 10)
	for i := range 10 {
		col := "c" + strconv.Itoa(i)
		v := "var_" + strconv.Itoa(i)
		val := "v" + strconv.Itoa(i)
		parts = append(parts, col+"/{"+v+"}")
		rawParts = append(rawParts, col+"/"+val)
		varNames = append(varNames, v)
		valsMap[v] = val
	}
	p := MustCompile(strings.Join(parts, "/"))
	raw := strings.Join(rawParts, "/")

	n, err := p.Parse(raw, ParseOptions{WildcardVariables: varNames})
	if err != nil || n.Len() != 10 {
		t.Fatalf("10-var Parse() = (%v, %v)", n, err)
	}
	formatted, err := p.FormatMap(valsMap)
	if err != nil || formatted != raw {
		t.Fatalf("10-var FormatMap() = (%q, %v), want %q", formatted, err, raw)
	}
	if !p.Parent().HasVariable("var_8") || p.Parent().HasVariable("var_9") {
		t.Error("10-var Parent() variable map mismatch")
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				if _, err := p.Parse(raw); err != nil {
					t.Errorf("concurrent Parse error: %v", err)
				}
				if !p.Match(raw) {
					t.Error("concurrent Match = false")
				}
				if _, err := p.Format("v0", "v1", "v2", "v3", "v4", "v5", "v6", "v7", "v8", "v9"); err != nil {
					t.Errorf("concurrent Format error: %v", err)
				}
			}
		})
	}
	wg.Wait()
}

func BenchmarkPatternParse(b *testing.B) {
	p := MustCompile("projects/{project}/shelves/{shelf}/books/{book}")
	raw := "projects/my-project/shelves/classics/books/les-miserables"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.Parse(raw); err != nil {
			b.Fatal(err)
		}
	}
}

var benchRuntimeService = "library.example.com"

func BenchmarkPatternParseFull(b *testing.B) {
	p := MustCompile("projects/{project}/shelves/{shelf}/books/{book}")
	raw := "//library.example.com/projects/my-project/shelves/classics/books/les-miserables"
	opts := ParseOptions{AllowFullName: true, Service: "library.example.com"}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.Parse(raw, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPatternParseRuntimeOptions(b *testing.B) {
	p := MustCompile("projects/{project}/shelves/{shelf}/books/{book}")
	raw := "//library.example.com/projects/my-project/shelves/classics/books/les-miserables"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.Parse(raw, ParseOptions{
			AllowFullName: true,
			Service:       benchRuntimeService,
			Field:         benchRuntimeField,
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPatternParseComplex(b *testing.B) {
	p := MustCompile("projects/{project}/items/{item_a}~{item_b}", PatternOptions{AllowComplexSegments: true})
	raw := "projects/my-project/items/alpha~beta"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.Parse(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPatternMatch(b *testing.B) {
	p := MustCompile("projects/{project}/shelves/{shelf}/books/{book}")
	raw := "projects/my-project/shelves/classics/books/les-miserables"
	b.ReportAllocs()
	for b.Loop() {
		if !p.Match(raw) {
			b.Fatal("unexpected mismatch")
		}
	}
}

func BenchmarkPatternFormat(b *testing.B) {
	p := MustCompile("projects/{project}/shelves/{shelf}/books/{book}")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.Format("my-project", "classics", "les-miserables"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPatternFormatFull(b *testing.B) {
	p := MustCompile("projects/{project}/shelves/{shelf}/books/{book}")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.FormatFull("library.example.com", "my-project", "classics", "les-miserables"); err != nil {
			b.Fatal(err)
		}
	}
}
