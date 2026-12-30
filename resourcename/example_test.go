package resourcename_test

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func Example() {
	// Compile a resource pattern once and extract variables from incoming names.
	p := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	name, err := p.Parse("publishers/acme/books/les-miserables")
	if err != nil {
		panic(err)
	}
	pub, _ := name.Get("publisher")
	book, _ := name.Get("book")
	fmt.Println(pub, book)
	// Output:
	// acme les-miserables
}

func ExampleCompile() {
	// Inspect the skeleton, terminal collection, and parent pattern of a compiled template.
	p, err := resourcename.Compile("publishers/{publisher}/books/{book}")
	if err != nil {
		panic(err)
	}
	fmt.Println(p.Skeleton(), p.Collection(), p.Parent().String())
	// Output:
	// publishers/*/books/* books publishers/{publisher}
}

func ExampleCompile_complexSegments() {
	// Opt in to multi-variable segments joined by a delimiter such as '~'.
	p, err := resourcename.Compile(
		"publishers/{publisher}/books/{edition}~{printing}",
		resourcename.PatternOptions{AllowComplexSegments: true},
	)
	if err != nil {
		panic(err)
	}
	name, err := p.Parse("publishers/acme/books/first~second")
	if err != nil {
		panic(err)
	}
	edition, _ := name.Get("edition")
	printing, _ := name.Get("printing")
	fmt.Println(edition, printing)
	// Output:
	// first second
}

func ExamplePattern_IsSingleton() {
	// Singleton patterns end with a literal segment and have no terminal ID variable.
	p := resourcename.MustCompile("publishers/{publisher}/settings")
	name, err := p.Parse("publishers/acme/settings")
	if err != nil {
		panic(err)
	}
	pub, _ := name.Get("publisher")
	fmt.Println(p.IsSingleton(), pub)
	// Output:
	// true acme
}

func ExamplePattern_Parse() {
	// Opt in to cross-collection parent wildcards ('-') when listing across parents.
	p := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	name, err := p.Parse("publishers/-/books/les-miserables", resourcename.ParseOptions{AllowParentWildcards: true})
	if err != nil {
		panic(err)
	}
	var publisher, book string
	if err := name.Scan(&publisher, &book); err != nil {
		panic(err)
	}
	fmt.Println(publisher, book, name.HasWildcard())
	// Output:
	// - les-miserables true
}

func ExamplePattern_Format() {
	// Format validated variable values back into a canonical relative resource name.
	p := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	raw, err := p.Format("acme", "les-miserables")
	if err != nil {
		panic(err)
	}
	fmt.Println(raw)
	// Output:
	// publishers/acme/books/les-miserables
}

func ExamplePattern_FormatMap() {
	// Format named variables from a map, allowing parent wildcards when requested.
	p := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	raw, err := p.FormatMap(
		map[string]string{"publisher": "-", "book": "les-miserables"},
		resourcename.FormatOptions{AllowParentWildcards: true},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(raw)
	// Output:
	// publishers/-/books/les-miserables
}

func ExampleName_Parent() {
	// Derive the immediate parent resource name from a parsed child name.
	p := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	name, err := p.Parse("publishers/acme/books/les-miserables")
	if err != nil {
		panic(err)
	}
	parent, ok := name.Parent()
	fmt.Println(ok, parent.String())
	// Output:
	// true publishers/acme
}

func ExampleName_WithVariable() {
	// Accept an input alias such as "me" and rewrite it to a canonical ID before returning.
	p := resourcename.MustCompile("users/{user}", resourcename.PatternOptions{
		Aliases: map[string][]string{"user": {"me"}},
	})
	name, err := p.Parse("users/me")
	if err != nil {
		panic(err)
	}
	resolved, err := name.WithVariable("user", "alice")
	if err != nil {
		panic(err)
	}
	fmt.Println(name.IsCanonical(), resolved.IsCanonical(), resolved.String())
	// Output:
	// false true users/alice
}

func ExampleNewDescriptor() {
	// Group multiple patterns under one resource type descriptor.
	desc, err := resourcename.NewDescriptor(resourcename.DescriptorConfig{
		Type: resourcename.MustParseResourceType("library.example.com/Book"),
		Patterns: []*resourcename.Pattern{
			resourcename.MustCompile("publishers/{publisher}/books/{book}"),
			resourcename.MustCompile("shelves/{shelf}/books/{book}"),
		},
		Singular: "book",
		Plural:   "books",
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(desc.PatternCount(), desc.ParentPatternCount())
	// Output:
	// 2 2
}

func ExampleDescriptor_Parse() {
	// Dispatch across multiple patterns and opt in to full "//service/..." names.
	desc := resourcename.MustNewDescriptor(resourcename.DescriptorConfig{
		Type: resourcename.MustParseResourceType("library.example.com/Book"),
		Patterns: []*resourcename.Pattern{
			resourcename.MustCompile("publishers/{publisher}/books/{book}"),
			resourcename.MustCompile("shelves/{shelf}/books/{book}"),
		},
	})
	name, err := desc.Parse(
		"//library.example.com/shelves/classics/books/les-miserables",
		resourcename.ParseOptions{AllowFullName: true},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(name.PatternIndex(), name.Service(), name.Relative())
	// Output:
	// 1 library.example.com shelves/classics/books/les-miserables
}

func ExampleDescriptor_ParseParent() {
	// Validate incoming List or Create parent names against the descriptor's parent patterns.
	desc := resourcename.MustNewDescriptor(resourcename.DescriptorConfig{
		Type:     resourcename.MustParseResourceType("library.example.com/Book"),
		Patterns: []*resourcename.Pattern{resourcename.MustCompile("publishers/{publisher}/books/{book}")},
	})
	parent, err := desc.ParseParent("publishers/acme")
	if err != nil {
		panic(err)
	}
	fmt.Println(parent.String())
	// Output:
	// publishers/acme
}

func ExampleValidateID() {
	// Enforce lowercase RFC 1123 resource ID rules and inspect structured failures.
	fmt.Println(resourcename.ValidateID("les-miserables"))

	err := resourcename.ValidateID("Invalid_ID", resourcename.IDOptions{Field: "book_id"})
	fmt.Println(errors.Is(err, resourcename.ErrIDInvalidFormat))
	fmt.Println(aipstatus.CodeOf(err))
	// Output:
	// <nil>
	// true
	// INVALID_ARGUMENT
}

func ExampleNewIDValidator() {
	// Reuse a compiled validator for custom ID constraints such as leading digits.
	validator, err := resourcename.NewIDValidator(resourcename.IDOptions{
		AllowLeadingDigit: true,
		MinLength:         4,
		Field:             "book_id",
	})
	if err != nil {
		panic(err)
	}

	fmt.Println(validator.Validate("550e8400-e29b-41d4-a716-446655440000"))
	fmt.Println(errors.Is(validator.Validate("ab"), resourcename.ErrIDTooShort))
	// Output:
	// <nil>
	// true
}

func ExampleGenerateID() {
	// Generate a compliant resource ID using a custom prefix and entropy source.
	entropy := bytes.NewReader([]byte{0, 1, 2, 3, 4, 5, 6, 7})
	id, err := resourcename.GenerateID(resourcename.GenerateOptions{
		Prefix: "book-",
		Length: 10,
		Rand:   entropy,
	})
	if err != nil {
		panic(err)
	}

	fmt.Println(id)
	// Output:
	// book-abcde
}

func ExampleValidateOrGenerateID() {
	// Validate caller-supplied IDs or generate one when the ID field is omitted.
	provided, err := resourcename.ValidateOrGenerateID("les-miserables")
	if err != nil {
		panic(err)
	}
	generated, err := resourcename.ValidateOrGenerateID("", resourcename.IDOptions{MaxLength: 12})
	if err != nil {
		panic(err)
	}
	fmt.Println(provided, len(generated))
	// Output:
	// les-miserables 12
}

func ExampleSplitFullName() {
	// Split a full "//service/relative" name into its service host and relative name.
	service, relative, ok := resourcename.SplitFullName("//library.example.com/publishers/acme/books/les-miserables")
	fmt.Println(ok, service, relative)
	// Output:
	// true library.example.com publishers/acme/books/les-miserables
}

func ExampleJoinFullName() {
	// Combine a service host and relative resource name into a full resource name.
	full, err := resourcename.JoinFullName("library.example.com", "publishers/acme/books/les-miserables")
	if err != nil {
		panic(err)
	}
	fmt.Println(full)
	// Output:
	// //library.example.com/publishers/acme/books/les-miserables
}

func ExampleValidate() {
	// Validate raw relative resource names without a compiled pattern.
	fmt.Println(resourcename.Validate("publishers/acme/books/les-miserables"))
	fmt.Println(errors.Is(resourcename.Validate("publishers/-/books/les-miserables"), resourcename.ErrWildcardNotAllowed))
	// Output:
	// <nil>
	// true
}

func ExampleParseResourceType() {
	// Parse a service-qualified resource type string into service and type components.
	rt, err := resourcename.ParseResourceType("library.example.com/Book")
	if err != nil {
		panic(err)
	}
	fmt.Println(rt.Service(), rt.Type())
	// Output:
	// library.example.com Book
}

func ExampleNewReference() {
	// Resolve a child_type reference to the allowed parent patterns of a resource descriptor.
	bookDesc := resourcename.MustNewDescriptor(resourcename.DescriptorConfig{
		Type:     resourcename.MustParseResourceType("library.example.com/Book"),
		Patterns: []*resourcename.Pattern{resourcename.MustCompile("publishers/{publisher}/books/{book}")},
	})
	ref, err := resourcename.NewReference("", "library.example.com/Book")
	if err != nil {
		panic(err)
	}
	parents, err := ref.Resolve(func(rt resourcename.ResourceType) (*resourcename.Descriptor, bool) {
		return bookDesc, rt == bookDesc.Type()
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(ref.String(), parents[0].String())
	// Output:
	// child_type:library.example.com/Book publishers/{publisher}
}

func ExampleIsNFC() {
	// Detect whether a UTF-8 string is already in Unicode Normalization Form C.
	fmt.Println(resourcename.IsNFC("estar\u00e9"))
	fmt.Println(resourcename.IsNFC("estare\u0301"))
	// Output:
	// true
	// false
}

func ExampleNormalizeNFC() {
	// Normalize decomposed UTF-8 text into Unicode NFC before persisting or comparing.
	normalized, err := resourcename.NormalizeNFC("estare\u0301")
	if err != nil {
		panic(err)
	}
	fmt.Println(resourcename.IsNFC(normalized))
	fmt.Println(normalized == "estar\u00e9")
	// Output:
	// true
	// true
}

func ExampleCodePointCount() {
	// Count Unicode code points rather than UTF-8 bytes for length limits.
	count, err := resourcename.CodePointCount("estar\u00e9")
	if err != nil {
		panic(err)
	}
	fmt.Println(count)
	// Output:
	// 6
}

func Example_workflow() {
	// End-to-end Create flow: validate parent, validate or generate ID, format, and build full name.
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	desc := resourcename.MustNewDescriptor(resourcename.DescriptorConfig{
		Type:     resourcename.MustParseResourceType("library.example.com/Book"),
		Patterns: []*resourcename.Pattern{bookPat},
		Singular: "book",
		Plural:   "books",
	})

	parent, err := desc.ParseParent("publishers/acme")
	if err != nil {
		panic(err)
	}
	pubID, _ := parent.Get("publisher")
	bookID, err := resourcename.ValidateOrGenerateID("les-miserables")
	if err != nil {
		panic(err)
	}
	formatted, err := bookPat.Format(pubID, bookID)
	if err != nil {
		panic(err)
	}
	parsed, err := desc.Parse(formatted)
	if err != nil {
		panic(err)
	}
	full, err := parsed.FullName("library.example.com")
	if err != nil {
		panic(err)
	}
	fmt.Println(parsed.Relative())
	fmt.Println(full)
	// Output:
	// publishers/acme/books/les-miserables
	// //library.example.com/publishers/acme/books/les-miserables
}
