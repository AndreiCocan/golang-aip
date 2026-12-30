package filtering_test

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/filtering"
)

func Example() {
	// Declare a typed book filter schema, compile an AIP-160 expression, and evaluate it.
	schema := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "status", Type: filtering.EnumType("PUBLISHED", "DRAFT")},
		{Name: "rating", Type: filtering.Int64Type()},
	})

	f, err := schema.Parse(`status = PUBLISHED AND rating >= 4`)
	if err != nil {
		panic(err)
	}

	matched, err := f.Evaluate(filtering.MapResolver{
		"status": "PUBLISHED",
		"rating": int64(5),
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("matched:", matched)
	// Output:
	// matched: true
}

func ExampleParse() {
	// Per AIP-160, OR binds tighter than AND, and NOT or '-' negates a factor.
	expr, err := filtering.Parse(`status = "PUBLISHED" AND rating >= 4 OR featured AND -archived`)
	if err != nil {
		panic(err)
	}
	andExpr := expr.(*filtering.AndExpr)
	fmt.Println("top terms:", andExpr.Len())
	fmt.Println("term 0:", andExpr.Term(0))
	fmt.Println("term 1:", andExpr.Term(1))
	fmt.Println("term 2:", andExpr.Term(2))
	// Output:
	// top terms: 3
	// term 0: status = "PUBLISHED"
	// term 1: rating >= 4 OR featured
	// term 2: -archived
}

func ExampleFormat() {
	// Format normalizes spacing, quotes, and operator syntax into canonical form.
	expr := filtering.MustParse(`labels.genre : 'classic' AND regex(title,'^Les')`)
	fmt.Println(filtering.Format(expr))
	// Output:
	// labels.genre:"classic" AND regex(title, "^Les")
}

func ExampleSchema_Parse_hasOperator() {
	// The ':' has operator checks repeated membership, map entries, and field presence (':*').
	schema := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "tags", Type: filtering.RepeatedType(filtering.StringType())},
		{Name: "labels", Type: filtering.MapTypeWithKeys(filtering.TypeString, filtering.StringType(), "lang")},
		{Name: "isbn", Type: filtering.StringType()},
	})

	f := schema.MustParse(`tags:"classic" AND labels.lang:"fr" AND isbn:*`)
	matched, err := f.Evaluate(filtering.MapResolver{
		"tags":   []string{"classic", "historical"},
		"labels": map[string]string{"lang": "fr"},
		"isbn":   "978-0-14-044430-8",
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("matched:", matched)
	// Output:
	// matched: true
}

func ExampleSchema_Parse_wildcards() {
	// Prefix and suffix '*' wildcards match string values and repeated elements.
	schema := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "title", Type: filtering.StringType()},
		{Name: "tags", Type: filtering.RepeatedType(filtering.StringType())},
	})

	f := schema.MustParse(`title = "*Miserables" AND tags:"class*"`)
	matched, err := f.Evaluate(filtering.MapResolver{
		"title": "Les Miserables",
		"tags":  []string{"classic", "novel"},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("matched:", matched)
	// Output:
	// matched: true
}

func ExampleFilter_Evaluate_unsetAncestor() {
	// Traversing through a nil or unset message ancestor evaluates to false without failing.
	schema := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "author", Type: filtering.MessageType(
			filtering.FieldSpec{Name: "name", Type: filtering.StringType()},
		)},
	})

	f := schema.MustParse(`author.name = "Victor Hugo"`)
	matched, err := f.Evaluate(filtering.MapResolver{})
	if err != nil {
		panic(err)
	}
	fmt.Println("matched:", matched)
	// Output:
	// matched: false
}

func ExampleFilter_Evaluate_functions() {
	// Register typed custom functions on the schema and bind handlers at evaluation time.
	schema := filtering.MustNewSchema(
		[]filtering.FieldSpec{
			{Name: "name", Type: filtering.StringType()},
		},
		filtering.SchemaOptions{
			Functions: []filtering.FunctionSpec{
				{
					Name: "regex",
					Params: []filtering.ParamSpec{
						{Kind: filtering.ParamField, Type: filtering.TypeString},
						{Kind: filtering.ParamLiteral, Type: filtering.TypeString},
					},
					ReturnType: filtering.TypeBool,
				},
			},
		},
	)

	f := schema.MustParse(`regex(name, "^publishers/acme/books/")`)
	matched, err := f.Evaluate(
		filtering.MapResolver{"name": "publishers/acme/books/les-miserables"},
		filtering.EvalOptions{
			Functions: map[string]filtering.FunctionHandler{
				"regex": func(args []filtering.Value) (filtering.Value, error) {
					s, _ := args[0].AsString()
					p, _ := args[1].AsString()
					ok, err := regexp.MatchString(p, s)
					return filtering.BoolValue(ok), err
				},
			},
		},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println("matched:", matched)
	// Output:
	// matched: true
}

func ExampleParse_limits() {
	// Enforce depth and clause limits to guard parsers against malicious expressions.
	_, err := filtering.Parse("a.b.c = 1", filtering.ParseOptions{
		Field:    "filter",
		MaxDepth: 2,
	})
	fmt.Println("too deep:", errors.Is(err, filtering.ErrTooDeep))

	if st, ok := errors.AsType[*aipstatus.Error](err); ok {
		fmt.Println("reason:", st.ErrorInfo().Reason)
		if br, ok := aipstatus.DetailAs[aipstatus.BadRequest](st); ok {
			fmt.Println("field:", br.FieldViolations[0].Field)
		}
	}
	// Output:
	// too deep: true
	// reason: FILTER_TOO_DEEP
	// field: filter
}

func Example_workflow() {
	// Combine enums, repeated wildcards, and nested message fields for a book catalog query.
	schema := filtering.MustNewSchema([]filtering.FieldSpec{
		{Name: "status", Type: filtering.EnumType("PUBLISHED", "DRAFT")},
		{Name: "tags", Type: filtering.RepeatedType(filtering.StringType())},
		{Name: "author", Type: filtering.MessageType(
			filtering.FieldSpec{Name: "name", Type: filtering.StringType()},
		)},
	})

	f := schema.MustParse(`status = PUBLISHED AND tags:"class*" AND author.name = "Victor Hugo"`)
	matched, err := f.Evaluate(filtering.MapResolver{
		"status": "PUBLISHED",
		"tags":   []string{"classic", "french"},
		"author": filtering.MapResolver{"name": "Victor Hugo"},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("canonical:", f.String())
	fmt.Println("matched:", matched)
	// Output:
	// canonical: status = PUBLISHED AND tags:"class*" AND author.name = "Victor Hugo"
	// matched: true
}
