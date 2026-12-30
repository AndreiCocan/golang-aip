package fields_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
)

func Example() {
	// Resolve an update mask against a schema; OUTPUT_ONLY fields are stripped silently.
	schema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
		{Name: "create_time", Kind: fields.KindScalar, Behaviors: fields.BehaviorOutputOnly},
	})

	mask := fields.MustParse("title,create_time")
	plan, err := schema.ResolveUpdate(mask)
	if err != nil {
		panic(err)
	}

	fmt.Println(plan.Mode(), plan.Covers("title"), plan.Covers("create_time"))
	// Output:
	// PARTIAL true false
}

func ExampleMask_fourStates() {
	// Mask distinguishes four states: omitted (zero), explicitly empty, wildcard, and explicit paths.
	omitted := fields.Omitted()
	empty := fields.Empty()
	wildcard := fields.Wildcard()
	explicit := fields.MustParse("title,author")

	fmt.Println("omitted:", omitted.IsOmitted(), omitted.IsEmpty(), omitted.IsWildcard())
	fmt.Println("empty:", empty.IsOmitted(), empty.IsEmpty(), empty.IsWildcard())
	fmt.Println("wildcard:", wildcard.IsOmitted(), wildcard.IsEmpty(), wildcard.IsWildcard())
	fmt.Println("explicit:", explicit.Len(), explicit.String())
	// Output:
	// omitted: true false false
	// empty: false true false
	// wildcard: false false true
	// explicit: 2 title,author
}

func ExampleParse() {
	// Normalize removes redundant descendant paths when an ancestor path is already selected.
	m, err := fields.Parse("author.given_name,title,author")
	if err != nil {
		panic(err)
	}
	fmt.Println(m.Normalize().String())
	fmt.Println(m.Covers("author.family_name"))
	// Output:
	// author,title
	// true
}

func ExampleParse_extensions() {
	// Opt in to map-key selectors and collection wildcards when needed.
	m, err := fields.Parse(
		"labels.`app.tier`,authors.*.given_name",
		fields.ParseOptions{
			AllowMapKeys:             true,
			AllowCollectionWildcards: true,
		},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(m.String())
	// Output:
	// labels.`app.tier`,authors.*.given_name
}

func ExampleSchema_ResolveUpdate() {
	// Output-only fields are ignored and immutable fields are separated from writable entries.
	schema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
		{Name: "create_time", Kind: fields.KindScalar, Behaviors: fields.BehaviorOutputOnly},
		{Name: "isbn", Kind: fields.KindScalar, Behaviors: fields.BehaviorImmutable},
	})

	mask := fields.MustParse("title,create_time,isbn")
	plan, err := schema.ResolveUpdate(mask)
	if err != nil {
		panic(err)
	}

	fmt.Println(plan.Mode())
	for e := range plan.Entries() {
		fmt.Println("write:", e.String())
	}
	for f := range plan.ImmutableFields() {
		fmt.Println("immutable:", f.Path())
	}
	// Output:
	// PARTIAL
	// write: title
	// immutable: isbn
}

func ExampleSchema_ResolveUpdate_immutableRejected() {
	// Supply a Changed callback to reject attempts to modify an immutable field.
	schema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "isbn", Kind: fields.KindScalar, Behaviors: fields.BehaviorImmutable},
	})

	_, err := schema.ResolveUpdate(fields.MustParse("isbn"), fields.UpdateOptions{
		Changed: func(path string) bool { return path == "isbn" },
	})
	fmt.Println(errors.Is(err, fields.ErrImmutableField), aipstatus.CodeOf(err))
	// Output:
	// true INVALID_ARGUMENT
}

func ExampleSchema_VerifyRequired() {
	// Verify required fields, including nested required fields inside populated messages.
	schema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "title", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
		{
			Name: "author",
			Kind: fields.KindMessage,
			Fields: []fields.FieldSpec{
				{Name: "given_name", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
			},
		},
	})

	err := schema.VerifyRequired(func(path string) bool {
		return path == "title" || path == "author"
	})
	fmt.Println(errors.Is(err, fields.ErrRequiredFieldMissing))
	if br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err); ok {
		fmt.Println("missing:", br.FieldViolations[0].Field)
	}
	// Output:
	// true
	// missing: author.given_name
}

func ExampleSchema_ResolveRead() {
	// Input-only fields such as ttl are stripped from read plans automatically.
	schema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
		{Name: "ttl", Kind: fields.KindScalar, Behaviors: fields.BehaviorInputOnly},
	})

	plan, err := schema.ResolveRead(fields.MustParse("name,title,ttl"))
	if err != nil {
		panic(err)
	}

	paths := make([]string, 0)
	for e := range plan.Entries() {
		paths = append(paths, e.String())
	}
	fmt.Println(paths)
	fmt.Println(len(slices.Collect(plan.IgnoredFields())))
	// Output:
	// [name title]
	// 1
}

func ExampleSchema_ResolveRead_camelCaseAliases() {
	// Enable CamelCaseAliases to accept JSON lowerCamelCase read masks and canonicalize paths to snake_case.
	schema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "display_name", Kind: fields.KindScalar},
		{
			Name: "book_author",
			Kind: fields.KindMessage,
			Fields: []fields.FieldSpec{
				{Name: "given_name", Kind: fields.KindScalar},
			},
		},
	}, fields.SchemaOptions{CamelCaseAliases: true})

	plan, err := schema.ResolveRead(fields.MustParse("displayName,bookAuthor.givenName"))
	if err != nil {
		panic(err)
	}

	paths := make([]string, 0)
	for p := range plan.Paths() {
		paths = append(paths, p.String())
	}
	fmt.Println(paths)
	fmt.Println(plan.Covers("display_name"), plan.Covers("displayName"))
	// Output:
	// [display_name book_author.given_name]
	// true true
}

func ExampleSchema_ResolveCreate() {
	// Create plans exclude identifier and output-only fields and verify required fields.
	schema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
		{Name: "create_time", Kind: fields.KindScalar, Behaviors: fields.BehaviorOutputOnly},
	})

	plan, err := schema.ResolveCreate(fields.CreateOptions{
		Truthy: func(path string) bool { return path == "title" },
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(plan.Covers("title"), plan.Covers("name"), plan.Covers("create_time"))
	// Output:
	// true false false
}

func ExampleNewViewRegistry() {
	// Intersect a resource view (defaulting to BASIC) with a caller's read mask.
	schema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
		{Name: "content", Kind: fields.KindScalar, Behaviors: fields.BehaviorOptional},
	})

	reg := fields.MustNewViewRegistry(schema, []fields.ViewSpec{
		{View: fields.ViewBasic, Paths: []string{"name", "title"}},
		{View: fields.ViewFull, All: true},
	})

	plan, err := reg.Resolve(fields.ViewUnspecified, fields.MustParse("title,content"))
	if err != nil {
		panic(err)
	}
	fmt.Println(plan.View(), plan.Covers("title"), plan.Covers("content"))
	// Output:
	// BASIC true false
}

func ExampleOptional() {
	// Distinguish an explicit zero value from an unset field using json omitzero.
	type Book struct {
		Rating fields.Optional[int] `json:"rating,omitzero"`
	}

	zeroRated, err := json.Marshal(Book{Rating: fields.Set(0)})
	if err != nil {
		panic(err)
	}
	unrated, err := json.Marshal(Book{Rating: fields.Unset[int]()})
	if err != nil {
		panic(err)
	}
	fmt.Println(string(zeroRated))
	fmt.Println(string(unrated))
	// Output:
	// {"rating":0}
	// {}
}

func ExampleMaskFromContext() {
	// Propagate a parsed read mask through request context across transport layers.
	ctx := fields.WithMask(context.Background(), fields.MustParse("title,author.name"))
	mask, ok := fields.MaskFromContext(ctx)
	fmt.Println(ok, mask.String())
	// Output:
	// true title,author.name
}

func Example_workflow() {
	// Combine update resolution with view-aware read projection on the same Book schema.
	schema := fields.MustNewSchema([]fields.FieldSpec{
		{Name: "name", Kind: fields.KindScalar, Behaviors: fields.BehaviorIdentifier},
		{Name: "title", Kind: fields.KindScalar, Behaviors: fields.BehaviorRequired},
		{Name: "summary", Kind: fields.KindScalar, Behaviors: fields.BehaviorOptional},
		{Name: "create_time", Kind: fields.KindScalar, Behaviors: fields.BehaviorOutputOnly},
	})
	views := fields.MustNewViewRegistry(schema, []fields.ViewSpec{
		{View: fields.ViewBasic, Paths: []string{"name", "title"}},
		{View: fields.ViewFull, All: true},
	})

	updatePlan, err := schema.ResolveUpdate(fields.MustParse("title,create_time"))
	if err != nil {
		panic(err)
	}
	ctx := fields.WithMask(context.Background(), fields.MustParse("name,title,summary"))
	readMask, _ := fields.MaskFromContext(ctx)
	readPlan, err := views.Resolve(fields.ViewBasic, readMask)
	if err != nil {
		panic(err)
	}

	fmt.Println("update covers title:", updatePlan.Covers("title"), "create_time:", updatePlan.Covers("create_time"))
	fmt.Println("read covers title:", readPlan.Covers("title"), "summary:", readPlan.Covers("summary"))
	// Output:
	// update covers title: true create_time: false
	// read covers title: true summary: false
}
