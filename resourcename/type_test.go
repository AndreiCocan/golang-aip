package resourcename

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestResourceTypeParseAndNew(t *testing.T) {
	valid := []struct {
		raw     string
		service string
		typ     string
	}{
		{"library.example.com/Book", "library.example.com", "Book"},
		{"a.b/A", "a.b", "A"},
		{"123.example.com/Shelf2", "123.example.com", "Shelf2"},
		{"my-service.v1.example.com/HTTP2Connection", "my-service.v1.example.com", "HTTP2Connection"},
		{strings.Repeat("a", 63) + ".com/Book", strings.Repeat("a", 63) + ".com", "Book"},
		{strings.Repeat("a.", 125) + "com/Book", strings.Repeat("a.", 125) + "com", "Book"},
	}

	for _, tc := range valid {
		t.Run("valid/"+tc.raw, func(t *testing.T) {
			rt, err := ParseResourceType(tc.raw)
			if err != nil {
				t.Fatalf("ParseResourceType(%q) unexpected error: %v", tc.raw, err)
			}
			if rt.Service() != tc.service || rt.Type() != tc.typ || rt.String() != tc.raw || rt.IsZero() {
				t.Errorf("got (%q, %q, %q, zero=%v), want (%q, %q, %q, false)",
					rt.Service(), rt.Type(), rt.String(), rt.IsZero(), tc.service, tc.typ, tc.raw)
			}
			rt2 := MustParseResourceType(tc.raw)
			rt3 := MustNewResourceType(tc.service, tc.typ)
			if rt != rt2 || rt != rt3 {
				t.Errorf("constructor mismatch: %v vs %v vs %v", rt, rt2, rt3)
			}
		})
	}

	invalid := []string{
		"",
		"library.example.com",
		"library.example.com/",
		"/Book",
		"library.example.com/Book/Extra",
		"localhost/Book",
		"a/Book",
		"1.2/Book",
		"a.123/Book",
		".example.com/Book",
		"example.com./Book",
		"a..b.com/Book",
		"-a.com/Book",
		"a-.com/Book",
		"Example.com/Book",
		"a_b.com/Book",
		strings.Repeat("a", 64) + ".com/Book",
		strings.Repeat("a.", 126) + "com/Book",
		"library.example.com/book",
		"library.example.com/Book_1",
		"library.example.com/Book-1",
		"library.example.com/1Book",
		"library.example.com/Caf\u00e9",
	}

	for _, raw := range invalid {
		t.Run("invalid/"+raw, func(t *testing.T) {
			rt, err := ParseResourceType(raw)
			if !errors.Is(err, ErrInvalidResourceType) || !rt.IsZero() {
				t.Errorf("ParseResourceType(%q) = (%v, %v), want zero and ErrInvalidResourceType", raw, rt, err)
			}
		})
	}
}

func TestResourceTypeZeroAndTextMarshaling(t *testing.T) {
	var zero ResourceType
	if !zero.IsZero() || zero.Service() != "" || zero.Type() != "" || zero.String() != "" {
		t.Fatalf("unexpected zero ResourceType: %+v", zero)
	}

	b, err := zero.MarshalText()
	if err != nil || len(b) != 0 {
		t.Fatalf("zero.MarshalText() = (%q, %v), want empty nil", b, err)
	}

	rt := MustParseResourceType("library.example.com/Book")
	b, err = rt.MarshalText()
	if err != nil || string(b) != "library.example.com/Book" {
		t.Fatalf("MarshalText() = (%q, %v)", b, err)
	}

	var decoded ResourceType
	if err := decoded.UnmarshalText(b); err != nil || decoded != rt {
		t.Fatalf("UnmarshalText(%q) = (%v, %v), want %v", b, decoded, err, rt)
	}
	if err := decoded.UnmarshalText(nil); err != nil || !decoded.IsZero() {
		t.Fatalf("UnmarshalText(nil) = (%v, %v), want zero", decoded, err)
	}
	if err := decoded.UnmarshalText([]byte("invalid")); !errors.Is(err, ErrInvalidResourceType) {
		t.Errorf("UnmarshalText(invalid) = %v, want ErrInvalidResourceType", err)
	}
	var nilRT *ResourceType
	if err := nilRT.UnmarshalText([]byte("library.example.com/Book")); !errors.Is(err, ErrInvalidResourceType) {
		t.Errorf("nil.UnmarshalText() = %v, want ErrInvalidResourceType", err)
	}
}

func TestResourceTypeMustPanics(t *testing.T) {
	assertPanicsWithError(t, ErrInvalidResourceType, func() { _ = MustParseResourceType("bad") })
	assertPanicsWithError(t, ErrInvalidResourceType, func() { _ = MustNewResourceType("bad", "Book") })
	assertPanicsWithError(t, ErrInvalidReference, func() { _ = MustNewReference("", "") })
}

func TestReferenceConstructionAndAccessors(t *testing.T) {
	bookRT := MustParseResourceType("library.example.com/Book")

	var zero Reference
	if !zero.IsZero() || zero.IsAny() || zero.IsType() || zero.IsChildType() || !zero.Type().IsZero() || !zero.ChildType().IsZero() || zero.String() != "" {
		t.Fatalf("unexpected zero Reference: %+v", zero)
	}
	if !TypeReference(ResourceType{}).IsZero() || !ChildTypeReference(ResourceType{}).IsZero() {
		t.Fatal("TypeReference/ChildTypeReference of zero ResourceType must be zero")
	}

	anyRef := MustNewReference(AnyResourceType, "")
	if anyRef != AnyReference() || !anyRef.IsAny() || anyRef.IsZero() || anyRef.IsType() || anyRef.IsChildType() || anyRef.String() != "*" {
		t.Fatalf("unexpected AnyReference: %+v", anyRef)
	}

	typeRef := MustNewReference("library.example.com/Book", "")
	if typeRef != TypeReference(bookRT) || !typeRef.IsType() || typeRef.Type() != bookRT || !typeRef.ChildType().IsZero() || typeRef.String() != "library.example.com/Book" {
		t.Fatalf("unexpected TypeReference: %+v", typeRef)
	}

	childRef := MustNewReference("", "library.example.com/Book")
	if childRef != ChildTypeReference(bookRT) || !childRef.IsChildType() || childRef.ChildType() != bookRT || !childRef.Type().IsZero() || childRef.String() != "child_type:library.example.com/Book" {
		t.Fatalf("unexpected ChildTypeReference: %+v", childRef)
	}

	invalid := []struct {
		name      string
		typeRef   string
		childRef  string
		wantExtra error
	}{
		{"neither", "", "", nil},
		{"both mutually exclusive", "library.example.com/Book", "library.example.com/Book", nil},
		{"child_type wildcard forbidden", "", AnyResourceType, ErrInvalidResourceType},
		{"invalid type", "bad", "", ErrInvalidResourceType},
		{"invalid child_type", "", "bad", ErrInvalidResourceType},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			ref, err := NewReference(tc.typeRef, tc.childRef)
			if !ref.IsZero() || !errors.Is(err, ErrInvalidReference) {
				t.Errorf("NewReference(%q, %q) = (%v, %v), want zero and ErrInvalidReference", tc.typeRef, tc.childRef, ref, err)
			}
			if tc.wantExtra != nil && !errors.Is(err, tc.wantExtra) {
				t.Errorf("NewReference(%q, %q) error = %v, want %v", tc.typeRef, tc.childRef, err, tc.wantExtra)
			}
		})
	}
}

func TestReferenceResolve(t *testing.T) {
	bookRT := MustParseResourceType("library.example.com/Book")
	topRT := MustParseResourceType("library.example.com/Publisher")

	bookP1 := MustCompile("publishers/{publisher}/books/{book}")
	bookP2 := MustCompile("shelves/{shelf}/books/{book}")
	bookDesc := MustNewDescriptor(DescriptorConfig{Type: bookRT, Patterns: []*Pattern{bookP1, bookP2}})
	topDesc := MustNewDescriptor(DescriptorConfig{Type: topRT, Patterns: []*Pattern{MustCompile("publishers/{publisher}")}})

	lookup := func(rt ResourceType) (*Descriptor, bool) {
		switch rt {
		case bookRT:
			return bookDesc, true
		case topRT:
			return topDesc, true
		default:
			return nil, false
		}
	}

	if _, err := (Reference{}).Resolve(lookup); !errors.Is(err, ErrInvalidReference) {
		t.Errorf("zero.Resolve() = %v, want ErrInvalidReference", err)
	}
	if pats, err := AnyReference().Resolve(nil); err != nil || pats != nil {
		t.Errorf("AnyReference().Resolve() = (%v, %v), want (nil, nil)", pats, err)
	}

	pats, err := TypeReference(bookRT).Resolve(lookup)
	if err != nil {
		t.Fatalf("TypeReference.Resolve() error: %v", err)
	}
	wantRaw := []string{"publishers/{publisher}/books/{book}", "shelves/{shelf}/books/{book}"}
	if diff := cmp.Diff(wantRaw, patternStrings(pats)); diff != "" {
		t.Errorf("TypeReference.Resolve() mismatch (-want +got):\n%s", diff)
	}
	pats[0] = nil
	if p0, _ := bookDesc.Pattern(0); p0 == nil {
		t.Error("mutating Resolve() result mutated Descriptor patterns")
	}

	parentPats, err := ChildTypeReference(bookRT).Resolve(lookup)
	if err != nil {
		t.Fatalf("ChildTypeReference.Resolve() error: %v", err)
	}
	if diff := cmp.Diff([]string{"publishers/{publisher}", "shelves/{shelf}"}, patternStrings(parentPats)); diff != "" {
		t.Errorf("ChildTypeReference.Resolve() mismatch (-want +got):\n%s", diff)
	}
	parentPats[0] = nil
	if bookDesc.ParentPatternCount() != 2 {
		t.Error("mutating Resolve() parent result affected Descriptor")
	}

	if topParents, err := ChildTypeReference(topRT).Resolve(lookup); err != nil || topParents != nil {
		t.Errorf("top-level ChildTypeReference.Resolve() = (%v, %v), want (nil, nil)", topParents, err)
	}

	missingRT := MustParseResourceType("library.example.com/Missing")
	for _, ref := range []Reference{TypeReference(missingRT), ChildTypeReference(missingRT)} {
		if _, err := ref.Resolve(lookup); !errors.Is(err, ErrDescriptorNotFound) {
			t.Errorf("%v.Resolve(missing) = %v, want ErrDescriptorNotFound", ref, err)
		}
		if _, err := ref.Resolve(nil); !errors.Is(err, ErrDescriptorNotFound) {
			t.Errorf("%v.Resolve(nil) = %v, want ErrDescriptorNotFound", ref, err)
		}
		if _, err := ref.Resolve(func(ResourceType) (*Descriptor, bool) { return nil, true }); !errors.Is(err, ErrDescriptorNotFound) {
			t.Errorf("%v.Resolve(nil desc) = %v, want ErrDescriptorNotFound", ref, err)
		}
	}
}

func patternStrings(pats []*Pattern) []string {
	out := make([]string, len(pats))
	for i, p := range pats {
		out[i] = p.String()
	}
	return out
}

func assertPanicsWithError(t *testing.T, want error, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected panic wrapping %v, got none", want)
		}
		err, ok := r.(error)
		if !ok || !errors.Is(err, want) {
			t.Fatalf("panic = %v, want error wrapping %v", r, want)
		}
	}()
	fn()
}
