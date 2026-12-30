package resourcename

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func TestNameZeroValue(t *testing.T) {
	var n Name
	if !n.IsZero() || n.String() != "" || n.Relative() != "" || n.Service() != "" || n.IsFull() ||
		n.Pattern() != nil || n.Descriptor() != nil || n.PatternIndex() != -1 || n.Len() != 0 ||
		n.HasWildcard() || n.IsWildcard("a") || n.HasAlias() || n.IsAlias("a") || n.IsCanonical() {
		t.Fatalf("unexpected zero Name behavior: %+v", n)
	}
	if _, ok := n.Get("a"); ok {
		t.Error("zero.Get() = true, want false")
	}
	if _, ok := n.At(0); ok {
		t.Error("zero.At(0) = true, want false")
	}
	if _, ok := n.Parent(); ok {
		t.Error("zero.Parent() = true, want false")
	}
	for range n.Values() {
		t.Fatal("zero.Values() yielded element")
	}
	var dst string
	if err := n.Scan(&dst); !errors.Is(err, ErrVariableMismatch) {
		t.Errorf("zero.Scan() = %v, want ErrVariableMismatch", err)
	}
	if _, err := n.WithVariable("a", "b"); !errors.Is(err, ErrVariableMismatch) {
		t.Errorf("zero.WithVariable() = %v, want ErrVariableMismatch", err)
	}
	assertIDError(t, func() error { _, e := n.Canonical(); return e }(), ErrNameEmpty, DefaultErrorDomain, ReasonNameEmpty, nil, "")
	assertIDError(t, func() error { _, e := n.FullName("library.example.com"); return e }(), ErrNameEmpty, DefaultErrorDomain, ReasonNameEmpty, nil, "")
}

func TestNameAccessorsParentAndCanonical(t *testing.T) {
	p := MustCompile("orgs/{org}/users/{user}/settings/rules/{rule}", PatternOptions{
		Aliases: map[string][]string{"user": {"me"}},
	})
	d := MustNewDescriptor(DescriptorConfig{
		Type:     MustParseResourceType("library.example.com/Rule"),
		Patterns: []*Pattern{p},
	})

	n, err := d.Parse("//library.example.com/orgs/acme/users/alice/settings/rules/r1", ParseOptions{AllowFullName: true})
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if n.IsZero() || !n.IsFull() || n.Service() != "library.example.com" ||
		n.Relative() != "orgs/acme/users/alice/settings/rules/r1" || n.Len() != 3 ||
		n.Descriptor() != d || n.Pattern() != p || n.PatternIndex() != 0 || !n.IsCanonical() {
		t.Fatalf("unexpected Name metadata: %+v", n)
	}
	if v, ok := n.Get("user"); !ok || v != "alice" {
		t.Errorf("Get(user) = (%q, %v), want (alice, true)", v, ok)
	}
	if _, ok := n.Get("missing"); ok {
		t.Error("Get(missing) = true, want false")
	}
	if v, ok := n.At(1); !ok || v != "alice" {
		t.Errorf("At(1) = (%q, %v), want (alice, true)", v, ok)
	}
	if _, ok := n.At(-1); ok {
		t.Error("At(-1) = ok, want false")
	}
	if _, ok := n.At(3); ok {
		t.Error("At(3) = ok, want false")
	}

	var pairs [][2]string
	for k, v := range n.Values() {
		pairs = append(pairs, [2]string{k, v})
	}
	if diff := cmp.Diff([][2]string{{"org", "acme"}, {"user", "alice"}, {"rule", "r1"}}, pairs); diff != "" {
		t.Errorf("Values() mismatch:\n%s", diff)
	}
	var firstKey string
	for k := range n.Values() {
		firstKey = k
		break
	}
	if firstKey != "org" {
		t.Errorf("Values() early break got %q, want org", firstKey)
	}

	var org, user, rule string
	if err := n.Scan(&org, &user, &rule); err != nil || org != "acme" || user != "alice" || rule != "r1" {
		t.Fatalf("Scan() = (%q, %q, %q, %v)", org, user, rule, err)
	}
	if err := n.Scan(&org); !errors.Is(err, ErrVariableMismatch) {
		t.Errorf("Scan(wrong count) = %v, want ErrVariableMismatch", err)
	}
	if err := n.Scan(&org, nil, &rule); !errors.Is(err, ErrVariableMismatch) {
		t.Errorf("Scan(nil dst) = %v, want ErrVariableMismatch", err)
	}

	canon, err := n.Canonical()
	if err != nil || canon != n.String() {
		t.Fatalf("Canonical() = (%q, %v)", canon, err)
	}
	fullOther, err := n.FullName("other.example.com")
	if err != nil || fullOther != "//other.example.com/orgs/acme/users/alice/settings/rules/r1" {
		t.Fatalf("FullName() = (%q, %v)", fullOther, err)
	}

	p1, ok := n.Parent()
	if !ok || p1.String() != "//library.example.com/orgs/acme/users/alice/settings" || !p1.IsFull() || p1.Descriptor() != nil || p1.PatternIndex() != -1 {
		t.Fatalf("Parent #1 = (%v, %v)", p1, ok)
	}
	p2, ok := p1.Parent()
	if !ok || p2.String() != "//library.example.com/orgs/acme/users/alice" {
		t.Fatalf("Parent #2 = (%v, %v)", p2, ok)
	}
	p3, ok := p2.Parent()
	if !ok || p3.String() != "//library.example.com/orgs/acme" {
		t.Fatalf("Parent #3 = (%v, %v)", p3, ok)
	}
	if _, ok := p3.Parent(); ok {
		t.Error("top-level Parent() = true, want false")
	}

	aliased, err := p.Parse("orgs/acme/users/me/settings/rules/r1")
	if err != nil || !aliased.HasAlias() || !aliased.IsAlias("user") || aliased.IsAlias("org") || aliased.IsAlias("missing") || aliased.IsCanonical() {
		t.Fatalf("aliased state unexpected: %+v", aliased)
	}
	if aPar, ok := aliased.Parent(); !ok || !aPar.HasAlias() || aPar.IsCanonical() {
		t.Errorf("aliased Parent() should preserve alias state: %+v", aPar)
	}
	assertIDError(t, func() error { _, e := aliased.Canonical(); return e }(),
		ErrNonCanonical, DefaultErrorDomain, ReasonNameNonCanonical, map[string]string{"variable": "user", "kind": "alias"}, "")
	assertIDError(t, func() error { _, e := aliased.FullName("library.example.com"); return e }(),
		ErrNonCanonical, DefaultErrorDomain, ReasonNameNonCanonical, map[string]string{"variable": "user", "kind": "alias"}, "")

	wild, err := p.Parse("orgs/-/users/alice/settings/rules/r1", ParseOptions{AllowParentWildcards: true})
	if err != nil || !wild.HasWildcard() || !wild.IsWildcard("org") || wild.IsWildcard("user") || wild.IsCanonical() {
		t.Fatalf("wildcard state unexpected: %+v", wild)
	}
	assertIDError(t, func() error { _, e := wild.Canonical(); return e }(),
		ErrNonCanonical, DefaultErrorDomain, ReasonNameNonCanonical, map[string]string{"variable": "org", "kind": "wildcard"}, "")
}

func TestNameWithVariableAndOverflow(t *testing.T) {
	p := MustCompile("orgs/{org}/users/{user}/books/{book}", PatternOptions{
		Aliases: map[string][]string{"user": {"me"}},
	})
	n, err := p.Parse("//library.example.com/orgs/-/users/me/books/b1", ParseOptions{AllowFullName: true, AllowParentWildcards: true})
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	n2, err := n.WithVariable("org", "acme-corp")
	if err != nil {
		t.Fatalf("WithVariable(org) error: %v", err)
	}
	n3, err := n2.WithVariable("user", "alice")
	if err != nil {
		t.Fatalf("WithVariable(user) error: %v", err)
	}
	if n3.String() != "//library.example.com/orgs/acme-corp/users/alice/books/b1" || !n3.IsCanonical() || !n3.IsFull() {
		t.Fatalf("resolved name = %q (canon=%v full=%v)", n3.String(), n3.IsCanonical(), n3.IsFull())
	}
	if v, _ := n3.Get("book"); v != "b1" {
		t.Errorf("shifted span Get(book) = %q, want b1", v)
	}
	if v, _ := n.Get("org"); v != "-" {
		t.Errorf("original Name mutated: org = %q", v)
	}

	if _, err := n3.WithVariable("missing", "x"); !errors.Is(err, ErrVariableMismatch) {
		t.Errorf("WithVariable(missing) = %v, want ErrVariableMismatch", err)
	}
	assertIDError(t, func() error { _, e := n3.WithVariable("user", "me"); return e }(),
		ErrNonCanonical, DefaultErrorDomain, ReasonNameNonCanonical, map[string]string{"variable": "user", "kind": "alias"}, "")
	assertIDError(t, func() error { _, e := n3.WithVariable("org", "-"); return e }(),
		ErrNonCanonical, DefaultErrorDomain, ReasonNameNonCanonical, map[string]string{"variable": "org", "kind": "wildcard"}, "")

	var patParts, rawParts []string
	for i := range 10 {
		s := strconv.Itoa(i)
		patParts = append(patParts, "c"+s+"/{var_"+s+"}")
		rawParts = append(rawParts, "c"+s+"/v"+s)
	}
	bigPat := MustCompile(strings.Join(patParts, "/"))
	big, err := bigPat.Parse(strings.Join(rawParts, "/"))
	if err != nil {
		t.Fatalf("big Parse error: %v", err)
	}
	bigPar, ok := big.Parent()
	if !ok || bigPar.Len() != 9 {
		t.Fatalf("big.Parent() = (%v, %v), want len 9", bigPar, ok)
	}
	if v, _ := bigPar.Get("var_8"); v != "v8" {
		t.Errorf("bigPar.Get(var_8) = %q, want v8", v)
	}
	bigMod, err := big.WithVariable("var_2", "longer-value")
	if err != nil {
		t.Fatalf("big.WithVariable error: %v", err)
	}
	if v, _ := bigMod.Get("var_9"); v != "v9" {
		t.Errorf("bigMod.Get(var_9) = %q, want v9", v)
	}
	if v, _ := big.Get("var_2"); v != "v2" {
		t.Errorf("original big Name mutated: var_2 = %q", v)
	}
}

func TestSplitAndJoinFullName(t *testing.T) {
	svc, rel, ok := SplitFullName("//library.example.com/books/les-miserables")
	if !ok || svc != "library.example.com" || rel != "books/les-miserables" {
		t.Fatalf("SplitFullName() = (%q, %q, %v)", svc, rel, ok)
	}
	for _, bad := range []string{
		"",
		"books/b1",
		"https://library.example.com/books/b1",
		"//library.example.com",
		"//library.example.com/",
		"///books/b1",
		"//library.example.com//books/b1",
		"//BAD.COM/books/b1",
		"//localhost/books/b1",
	} {
		if s, r, ok := SplitFullName(bad); ok || s != "" || r != "" {
			t.Errorf("SplitFullName(%q) = (%q, %q, %v), want empty false", bad, s, r, ok)
		}
	}

	joined, err := JoinFullName("library.example.com", "books/les-miserables")
	if err != nil || joined != "//library.example.com/books/les-miserables" {
		t.Fatalf("JoinFullName() = (%q, %v)", joined, err)
	}
	assertIDError(t, func() error { _, e := JoinFullName("bad", "books/b1"); return e }(),
		ErrNameInvalidFormat, DefaultErrorDomain, ReasonNameInvalidFormat, map[string]string{"constraint": constraintInvalidService}, "")
	assertIDError(t, func() error { _, e := JoinFullName("library.example.com", "//library.example.com/books/b1"); return e }(),
		ErrNameInvalidFormat, DefaultErrorDomain, ReasonNameInvalidFormat, map[string]string{"constraint": constraintFullNameNotAllow}, "")
	assertIDError(t, func() error { _, e := JoinFullName("library.example.com", "books/-"); return e }(),
		ErrWildcardNotAllowed, DefaultErrorDomain, ReasonWildcardNotAllowed, map[string]string{"variable": ""}, "")
}

func TestValidate(t *testing.T) {
	valid := []struct {
		name string
		raw  string
		opts []ParseOptions
	}{
		{"collection and ID", "books/les-miserables", nil},
		{"nested", "projects/p1/shelves/s1/books/b1", nil},
		{"singleton", "users/u1/settings", nil},
		{"unicode NFC", "books/caf\u00e9", nil},
		{"full name", "//library.example.com/books/b1", []ParseOptions{{AllowFullName: true, Service: "library.example.com"}}},
		{"require full name", "//library.example.com/books/b1", []ParseOptions{{RequireFullName: true}}},
		{"wildcards", "projects/-/books/-", []ParseOptions{{AllowWildcards: true}}},
		{"parent wildcards", "projects/-/books/b1", []ParseOptions{{AllowParentWildcards: true}}},
		{"singleton parent wildcard", "users/-/settings", []ParseOptions{{AllowParentWildcards: true}}},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := Validate(tc.raw, tc.opts...); err != nil {
				t.Errorf("Validate(%q) = %v, want nil", tc.raw, err)
			}
		})
	}

	invalid := []struct {
		name         string
		raw          string
		opts         []ParseOptions
		wantSentinel error
		wantReason   string
		wantMetadata map[string]string
		wantField    string
	}{
		{"empty", "", nil, ErrNameEmpty, ReasonNameEmpty, nil, ""},
		{"invalid UTF-8", "books/\xff", nil, ErrInvalidUTF8, ReasonInvalidUTF8, nil, ""},
		{"NFD", "books/cafe\u0301", nil, ErrNameNotNFC, ReasonNameNotNFC, nil, ""},
		{"single segment", "books", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintPatternMismatch}, ""},
		{"invalid collection", "Books/b1", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintInvalidCollect}, ""},
		{"leading slash", "/books/b1", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintLeadingSlash}, ""},
		{"trailing slash", "books/b1/", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintTrailingSlash}, ""},
		{"empty segment", "books//b1", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintEmptySegment}, ""},
		{"scheme", "https://example.com/books/b1", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintSchemeNotAllowed}, ""},
		{"full disallowed", "//library.example.com/books/b1", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintFullNameNotAllow}, ""},
		{"full required", "books/b1", []ParseOptions{{RequireFullName: true}}, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintFullNameRequired}, ""},
		{"dot segment", "books/..", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintDotSegment}, ""},
		{"query char", "books/b1?x=1", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintDisallowedCharacter}, ""},
		{"fragment char", "books/b1#top", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintDisallowedCharacter}, ""},
		{"whitespace", "books/b 1", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintWhitespaceNotAllowed}, ""},
		{"control char", "books/b\x001", nil, ErrNameInvalidFormat, ReasonNameInvalidFormat, map[string]string{"constraint": constraintControlCharacter}, ""},
		{"wildcard disallowed", "books/-", nil, ErrWildcardNotAllowed, ReasonWildcardNotAllowed, map[string]string{"variable": ""}, ""},
		{"terminal wildcard with parent wildcards", "projects/p1/books/-", []ParseOptions{{AllowParentWildcards: true}}, ErrWildcardNotAllowed, ReasonWildcardNotAllowed, map[string]string{"variable": ""}, ""},
		{"with field", "books/-", []ParseOptions{{Field: "name"}}, ErrWildcardNotAllowed, ReasonWildcardNotAllowed, map[string]string{"variable": ""}, "name"},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			err := Validate(tc.raw, tc.opts...)
			assertIDError(t, err, tc.wantSentinel, DefaultErrorDomain, tc.wantReason, tc.wantMetadata, tc.wantField)
		})
	}

	for _, badOpt := range [][]ParseOptions{
		{{}, {}},
		{{WildcardVariables: []string{"book"}}},
		{{Service: "library.example.com"}},
		{{Field: "   "}},
	} {
		err := Validate("books/b1", badOpt...)
		if !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalidOption", badOpt, err)
		}
		if _, ok := aipstatus.FromError(err); ok {
			t.Errorf("option error must not be *aipstatus.Error: %v", err)
		}
	}
}

func BenchmarkNameParent(b *testing.B) {
	p := MustCompile("projects/{project}/shelves/{shelf}/books/{book}")
	n, err := p.Parse("projects/my-project/shelves/classics/books/les-miserables")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := n.Parent(); !ok {
			b.Fatal("unexpected missing parent")
		}
	}
}

func BenchmarkValidate(b *testing.B) {
	raw := "projects/my-project/shelves/classics/books/les-miserables"
	b.ReportAllocs()
	for b.Loop() {
		if err := Validate(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSplitFullName(b *testing.B) {
	raw := "//library.example.com/projects/my-project/shelves/classics/books/les-miserables"
	b.ReportAllocs()
	for b.Loop() {
		if _, _, ok := SplitFullName(raw); !ok {
			b.Fatal("unexpected split failure")
		}
	}
}

func BenchmarkJoinFullName(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := JoinFullName("library.example.com", "projects/my-project/shelves/classics/books/les-miserables"); err != nil {
			b.Fatal(err)
		}
	}
}
