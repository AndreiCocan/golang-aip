package resourcename

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func TestNewDescriptorAndMetadata(t *testing.T) {
	rt := MustParseResourceType("library.example.com/Book")
	p1 := MustCompile("publishers/{publisher}/books/{book}")
	p2 := MustCompile("publishers/{publisher}/legacyBooks/{book}")
	p3 := MustCompile("shelves/{shelf}/books/{book}")

	input := []*Pattern{p1, p2, p3}
	d := MustNewDescriptor(DescriptorConfig{
		Type:      rt,
		Patterns:  input,
		Singular:  "book",
		Plural:    "books",
		NameField: "resource_name",
	})
	input[0] = nil

	if d.Type() != rt || d.Singular() != "book" || d.Plural() != "books" || d.NameField() != "resource_name" ||
		d.HasSingleton() || d.PatternCount() != 3 || d.ParentPatternCount() != 2 {
		t.Fatalf("unexpected descriptor metadata: type=%v sing=%q plur=%q nf=%q singleton=%v pc=%d ppc=%d",
			d.Type(), d.Singular(), d.Plural(), d.NameField(), d.HasSingleton(), d.PatternCount(), d.ParentPatternCount())
	}
	if p0, ok := d.PrimaryPattern(); !ok || p0 != p1 {
		t.Errorf("PrimaryPattern() = (%v, %v), want %v", p0, ok, p1)
	}
	if _, ok := d.Pattern(-1); ok {
		t.Error("Pattern(-1) = ok, want false")
	}
	if _, ok := d.Pattern(3); ok {
		t.Error("Pattern(3) = ok, want false")
	}
	if diff := cmp.Diff([]string{p1.String(), p2.String(), p3.String()}, patternStrings(slices.Collect(d.Patterns()))); diff != "" {
		t.Errorf("Patterns() mismatch:\n%s", diff)
	}
	if diff := cmp.Diff([]string{"publishers/{publisher}", "shelves/{shelf}"}, patternStrings(slices.Collect(d.ParentPatterns()))); diff != "" {
		t.Errorf("ParentPatterns() mismatch:\n%s", diff)
	}

	var firstPat *Pattern
	for p := range d.Patterns() {
		firstPat = p
		break
	}
	var firstParent *Pattern
	for p := range d.ParentPatterns() {
		firstParent = p
		break
	}
	if firstPat != p1 || firstParent.String() != "publishers/{publisher}" {
		t.Errorf("early break mismatch: pat=%v parent=%v", firstPat, firstParent)
	}

	singRT := MustParseResourceType("library.example.com/Settings")
	singDesc := MustNewDescriptor(DescriptorConfig{
		Type:     singRT,
		Patterns: []*Pattern{MustCompile("users/{user}/settings")},
		Singular: "settings",
		Plural:   "settings",
	})
	if !singDesc.HasSingleton() || singDesc.NameField() != "name" {
		t.Fatalf("unexpected singleton descriptor: hasSingleton=%v nameField=%q", singDesc.HasSingleton(), singDesc.NameField())
	}
}

func TestNewDescriptorErrorsAndCollisions(t *testing.T) {
	rt := MustParseResourceType("library.example.com/Book")
	p1 := MustCompile("users/{user}/books/{book}")
	pDup := MustCompile("users/{owner}/books/{item}")
	sing := MustCompile("users/{user}/settings")
	slashObj := MustCompile("buckets/{bucket}/objects/{object}", PatternOptions{AllowTerminalSlash: true})
	slashChild := MustCompile("buckets/{bucket}/objects/{object}/versions/{version}")
	slashTop := MustCompile("users/{user}", PatternOptions{AllowTerminalSlash: true})
	cfgVar := MustCompile("projects/{project}/configs/{config}")
	cfgLit := MustCompile("projects/{project}/configs/default")

	tests := []struct {
		name    string
		cfg     DescriptorConfig
		wantErr error
	}{
		{"zero type", DescriptorConfig{Patterns: []*Pattern{p1}}, ErrInvalidDescriptor},
		{"empty patterns", DescriptorConfig{Type: rt}, ErrInvalidDescriptor},
		{"nil pattern element", DescriptorConfig{Type: rt, Patterns: []*Pattern{p1, nil}}, ErrInvalidDescriptor},
		{"zero pattern element", DescriptorConfig{Type: rt, Patterns: []*Pattern{{}}}, ErrInvalidDescriptor},
		{"singleton missing both", DescriptorConfig{Type: rt, Patterns: []*Pattern{sing}}, ErrInvalidDescriptor},
		{"singleton missing plural", DescriptorConfig{Type: rt, Patterns: []*Pattern{sing}, Singular: "settings"}, ErrInvalidDescriptor},
		{"singleton missing singular", DescriptorConfig{Type: rt, Patterns: []*Pattern{sing}, Plural: "settings"}, ErrInvalidDescriptor},
		{"duplicate skeleton", DescriptorConfig{Type: rt, Patterns: []*Pattern{p1, pDup}}, ErrDuplicatePattern},
		{"equal-length literal/var overlap", DescriptorConfig{Type: rt, Patterns: []*Pattern{cfgVar, cfgLit}, Singular: "cfg", Plural: "cfgs"}, ErrDuplicatePattern},
		{"terminal slash overlap forward", DescriptorConfig{Type: rt, Patterns: []*Pattern{slashObj, slashChild}}, ErrDuplicatePattern},
		{"terminal slash overlap reverse", DescriptorConfig{Type: rt, Patterns: []*Pattern{slashChild, slashObj}}, ErrDuplicatePattern},
		{"terminal slash overlap singleton", DescriptorConfig{Type: rt, Patterns: []*Pattern{slashTop, sing}, Singular: "s", Plural: "ss"}, ErrDuplicatePattern},
		{"invalid singular", DescriptorConfig{Type: rt, Patterns: []*Pattern{p1}, Singular: "Book"}, ErrInvalidOption},
		{"invalid plural", DescriptorConfig{Type: rt, Patterns: []*Pattern{p1}, Plural: "book_list"}, ErrInvalidOption},
		{"invalid name field", DescriptorConfig{Type: rt, Patterns: []*Pattern{p1}, NameField: "BookName"}, ErrInvalidOption},
		{"invalid field", DescriptorConfig{Type: rt, Patterns: []*Pattern{p1}, Field: "   "}, ErrInvalidOption},
		{"invalid error domain", DescriptorConfig{Type: rt, Patterns: []*Pattern{p1}, ErrorDomain: "bad domain"}, ErrInvalidOption},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d, err := NewDescriptor(tc.cfg)
			if d != nil || !errors.Is(err, tc.wantErr) {
				t.Errorf("NewDescriptor() = (%v, %v), want nil and %v", d, err, tc.wantErr)
			}
			if _, ok := aipstatus.FromError(err); ok {
				t.Errorf("constructor error must not be *aipstatus.Error: %v", err)
			}
		})
	}

	assertPanicsWithError(t, ErrInvalidDescriptor, func() { _ = MustNewDescriptor(DescriptorConfig{Patterns: []*Pattern{p1}}) })

	otherColl := MustCompile("buckets/{bucket}/files/{file}/versions/{version}")
	if _, err := NewDescriptor(DescriptorConfig{Type: rt, Patterns: []*Pattern{slashObj, otherColl}}); err != nil {
		t.Fatalf("non-overlapping terminal slash rejected: %v", err)
	}
}

func TestDescriptorNilAndZeroReceiver(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    *Descriptor
	}{
		{"nil", nil},
		{"zero", &Descriptor{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := tc.d
			if !d.Type().IsZero() || d.Singular() != "" || d.Plural() != "" || d.NameField() != "" ||
				d.HasSingleton() || d.PatternCount() != 0 || d.ParentPatternCount() != 0 ||
				len(slices.Collect(d.Patterns())) != 0 || len(slices.Collect(d.ParentPatterns())) != 0 ||
				d.Match("books/a") || d.MatchParent("users/a") {
				t.Fatalf("%s *Descriptor accessors/Match returned non-zero values", tc.name)
			}
			if _, ok := d.PrimaryPattern(); ok {
				t.Errorf("%s.PrimaryPattern() = true, want false", tc.name)
			}
			if _, ok := d.Pattern(0); ok {
				t.Errorf("%s.Pattern(0) = true, want false", tc.name)
			}
			if _, err := d.Parse("books/a"); !errors.Is(err, ErrInvalidDescriptor) {
				t.Errorf("%s.Parse() = %v, want ErrInvalidDescriptor", tc.name, err)
			}
			if _, err := d.ParseParent("users/a"); !errors.Is(err, ErrInvalidDescriptor) {
				t.Errorf("%s.ParseParent() = %v, want ErrInvalidDescriptor", tc.name, err)
			}
		})
	}
}

func TestDescriptorParseAndMatch(t *testing.T) {
	rt := MustParseResourceType("library.example.com/Book")
	p0 := MustCompile("publishers/{publisher}/books/{book}", PatternOptions{Field: "pat_field", ErrorDomain: "pat.example.com"})
	p1 := MustCompile("orgs/{org}/shelves/{shelf}/books/{book}")
	p2 := MustCompile("items/{item_a}~{item_b}", PatternOptions{AllowComplexSegments: true})
	d := MustNewDescriptor(DescriptorConfig{
		Type:        rt,
		Patterns:    []*Pattern{p0, p1, p2},
		Field:       "desc_field",
		ErrorDomain: "desc.example.com",
	})

	n0, err := d.Parse("publishers/p1/books/b1")
	if err != nil || n0.Descriptor() != d || n0.Pattern() != p0 || n0.PatternIndex() != 0 {
		t.Fatalf("Parse(p0) = (%v, %v)", n0, err)
	}
	n1, err := d.Parse("orgs/o1/shelves/s1/books/b1")
	if err != nil || n1.Descriptor() != d || n1.Pattern() != p1 || n1.PatternIndex() != 1 || !d.Match("orgs/o1/shelves/s1/books/b1") {
		t.Fatalf("Parse(p1) = (%v, %v)", n1, err)
	}

	nFull, err := d.Parse("//library.example.com/publishers/p1/books/b1", ParseOptions{AllowFullName: true})
	if err != nil || !nFull.IsFull() || nFull.Service() != "library.example.com" || !d.Match("//library.example.com/publishers/p1/books/b1", ParseOptions{AllowFullName: true}) {
		t.Fatalf("Parse(full default service) = (%v, %v)", nFull, err)
	}
	if _, err := d.Parse("//other.example.com/publishers/p1/books/b1", ParseOptions{RequireFullName: true}); !errors.Is(err, ErrServiceMismatch) {
		t.Errorf("Parse(wrong service) = %v, want ErrServiceMismatch", err)
	}
	if d.Match("//other.example.com/publishers/p1/books/b1", ParseOptions{AllowFullName: true}) {
		t.Error("Match(wrong service) = true, want false")
	}
	if _, err := d.Parse("//other.example.com/publishers/p1/books/b1", ParseOptions{AllowFullName: true, Service: "other.example.com"}); err != nil {
		t.Errorf("Parse(override service) unexpected error: %v", err)
	}

	_, err = d.Parse("publishers/INVALID/books/b1")
	assertIDError(t, err, ErrIDInvalidFormat, "desc.example.com", ReasonIDInvalidFormat, map[string]string{"constraint": constraintLowercaseOnly}, "desc_field")
	_, err = d.Parse("publishers/INVALID/books/b1", ParseOptions{Field: "req_field", ErrorDomain: "req.example.com"})
	assertIDError(t, err, ErrIDInvalidFormat, "req.example.com", ReasonIDInvalidFormat, map[string]string{"constraint": constraintLowercaseOnly}, "req_field")

	_, err = d.Parse("unknown/u1/books/b1")
	assertIDError(t, err, ErrNameInvalidFormat, "desc.example.com", ReasonNameInvalidFormat, map[string]string{"constraint": constraintPatternMismatch}, "desc_field")
	if d.Match("unknown/u1/books/b1") {
		t.Error("Match(unknown) = true, want false")
	}

	if _, err := d.Parse("orgs/-/shelves/s1/books/b1", ParseOptions{WildcardVariables: []string{"org"}}); err != nil {
		t.Errorf("Parse(WildcardVariables(org)) error: %v", err)
	}
	if _, err := d.Parse("publishers/p1/books/b1", ParseOptions{WildcardVariables: []string{"missing"}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("unknown wildcard var = %v, want ErrInvalidOption", err)
	}
	if _, err := d.Parse("publishers/p1/books/b1", ParseOptions{WildcardVariables: []string{"item_a"}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("complex-only wildcard var = %v, want ErrInvalidOption", err)
	}
	if _, err := d.Parse("publishers/p1/books/b1", ParseOptions{}, ParseOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("multiple ParseOptions = %v, want ErrInvalidOption", err)
	}
	if d.Match("publishers/p1/books/b1", ParseOptions{WildcardVariables: []string{"missing"}}) || d.Match("publishers/p1/books/b1", ParseOptions{Service: "library.example.com"}) {
		t.Error("Match() with invalid options must return false")
	}
}

func TestDescriptorParseParentAndMatchParent(t *testing.T) {
	rt := MustParseResourceType("pubsub.example.com/Topic")
	p0 := MustCompile("projects/{project}/topics/{topic}")
	p1 := MustCompile("orgs/{org}/projects/{project}/topics/{topic}")
	d := MustNewDescriptor(DescriptorConfig{Type: rt, Patterns: []*Pattern{p0, p1}})

	par, err := d.ParseParent("projects/p1")
	if err != nil || par.Descriptor() != nil || par.PatternIndex() != -1 || par.String() != "projects/p1" || !d.MatchParent("projects/p1") {
		t.Fatalf("ParseParent(projects/p1) = (%v, %v)", par, err)
	}
	parFull, err := d.ParseParent("//cloudresourcemanager.example.com/projects/p1", ParseOptions{AllowFullName: true})
	if err != nil || !parFull.IsFull() || parFull.Service() != "cloudresourcemanager.example.com" || !d.MatchParent("//cloudresourcemanager.example.com/projects/p1", ParseOptions{AllowFullName: true}) {
		t.Fatalf("ParseParent(cross-service) = (%v, %v)", parFull, err)
	}
	if _, err := d.ParseParent("//other.example.com/projects/p1", ParseOptions{AllowFullName: true, Service: "cloudresourcemanager.example.com"}); !errors.Is(err, ErrServiceMismatch) {
		t.Errorf("ParseParent(service mismatch) = %v, want ErrServiceMismatch", err)
	}
	if _, err := d.ParseParent("orgs/-/projects/p1", ParseOptions{AllowParentWildcards: true}); err != nil {
		t.Errorf("ParseParent(orgs/-/projects/p1, AllowParentWildcards) error: %v", err)
	}
	if _, err := d.ParseParent("projects/-", ParseOptions{AllowParentWildcards: true}); !errors.Is(err, ErrWildcardNotAllowed) {
		t.Errorf("ParseParent(projects/-, AllowParentWildcards) = %v, want ErrWildcardNotAllowed", err)
	}
	if _, err := d.ParseParent("projects/p1", ParseOptions{WildcardVariables: []string{"topic"}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ParseParent(child var in WildcardVariables) = %v, want ErrInvalidOption", err)
	}
	if d.MatchParent("projects/p1", ParseOptions{WildcardVariables: []string{"topic"}}) || d.MatchParent("projects/p1", ParseOptions{Service: "a.example.com"}) {
		t.Error("MatchParent() with invalid options must return false")
	}

	top := MustNewDescriptor(DescriptorConfig{
		Type:     MustParseResourceType("library.example.com/Book"),
		Patterns: []*Pattern{MustCompile("books/{book}")},
	})
	if top.MatchParent("books/b1") {
		t.Error("top-level MatchParent = true, want false")
	}
	_, err = top.ParseParent("books/b1")
	assertIDError(t, err, ErrNameInvalidFormat, DefaultErrorDomain, ReasonNameInvalidFormat, map[string]string{"constraint": constraintPatternMismatch}, "")
}

func TestDescriptorConcurrentUse(t *testing.T) {
	rt := MustParseResourceType("library.example.com/Book")
	d := MustNewDescriptor(DescriptorConfig{
		Type: rt,
		Patterns: []*Pattern{
			MustCompile("publishers/{publisher}/books/{book}"),
			MustCompile("shelves/{shelf}/books/{book}"),
		},
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				if _, err := d.Parse("shelves/s1/books/b1"); err != nil {
					t.Errorf("concurrent Parse error: %v", err)
				}
				if !d.Match("publishers/p1/books/b1") {
					t.Error("concurrent Match = false")
				}
				if _, err := d.ParseParent("shelves/s1"); err != nil {
					t.Errorf("concurrent ParseParent error: %v", err)
				}
				if !d.MatchParent("publishers/p1") {
					t.Error("concurrent MatchParent = false")
				}
			}
		})
	}
	wg.Wait()
}

func BenchmarkDescriptorParse(b *testing.B) {
	rt := MustParseResourceType("library.example.com/Book")
	d := MustNewDescriptor(DescriptorConfig{
		Type: rt,
		Patterns: []*Pattern{
			MustCompile("publishers/{publisher}/books/{book}"),
			MustCompile("projects/{project}/shelves/{shelf}/books/{book}"),
		},
	})
	raw := "projects/my-project/shelves/classics/books/les-miserables"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := d.Parse(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDescriptorParseParent(b *testing.B) {
	rt := MustParseResourceType("library.example.com/Book")
	d := MustNewDescriptor(DescriptorConfig{
		Type: rt,
		Patterns: []*Pattern{
			MustCompile("publishers/{publisher}/books/{book}"),
			MustCompile("projects/{project}/shelves/{shelf}/books/{book}"),
		},
	})
	raw := "projects/my-project/shelves/classics"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := d.ParseParent(raw); err != nil {
			b.Fatal(err)
		}
	}
}
