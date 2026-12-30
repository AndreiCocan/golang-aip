package ordering_test

import (
	"errors"
	"fmt"
	"strings"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/ordering"
)

func Example() {
	// Define sortable fields with ordering.Paths; the tie-breaker appends automatically.
	schema := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields:       ordering.Paths("create_time", "rating", "book_id"),
		DefaultOrder: "create_time desc",
		TieBreaker:   "book_id",
	})

	plan, err := schema.Parse("rating desc")
	if err != nil {
		panic(err)
	}
	fmt.Println(plan.String())
	// Output:
	// rating desc, book_id
}

func ExampleParse() {
	// Parse an AIP-132 order_by string and inspect each field path and direction.
	ord, err := ordering.Parse("create_time desc, author.name")
	if err != nil {
		panic(err)
	}
	fmt.Println("canonical:", ord.String())
	for term := range ord.Terms() {
		fmt.Println(term.Path(), term.Direction())
	}
	// Output:
	// canonical: create_time desc, author.name
	// create_time DESC
	// author.name ASC
}

func ExampleSchema_Parse() {
	// Enable CamelCaseAliases to map JSON camelCase field names to canonical snake_case paths.
	schema := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields:           ordering.Paths("create_time", "rating", "book_id"),
		CamelCaseAliases: true,
		DefaultOrder:     "create_time desc",
		TieBreaker:       "book_id",
	})

	plan, err := schema.Parse("rating desc, createTime")
	if err != nil {
		panic(err)
	}
	fmt.Println("plan:", plan.String())
	fmt.Println("used default:", plan.UsedDefault())
	fmt.Println("has tie-breaker:", plan.HasTieBreaker())
	// Output:
	// plan: rating desc, create_time, book_id
	// used default: false
	// has tie-breaker: true
}

func ExampleSchema_Resolve_wildcardParent() {
	// Explicit order_by is rejected on wildcard parents ('-') by default; opt in with AllowCrossParent.
	strict := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields:       ordering.Paths("create_time", "book_id"),
		DefaultOrder: "create_time desc",
		TieBreaker:   "book_id",
	})

	_, err := strict.Resolve(
		ordering.MustParse("create_time"),
		ordering.ResolveOptions{WildcardParent: true, Field: "order_by"},
	)
	fmt.Println("rejected:", errors.Is(err, ordering.ErrCrossParentNotAllowed))
	if st, ok := errors.AsType[*aipstatus.Error](err); ok {
		fmt.Println("reason:", st.ErrorInfo().Reason)
	}

	// Empty order_by falls back to best-effort default ordering on wildcard parents.
	defaultPlan, err := strict.Resolve(ordering.Order{}, ordering.ResolveOptions{WildcardParent: true})
	if err != nil {
		panic(err)
	}
	fmt.Println("default best-effort:", defaultPlan.BestEffort(), defaultPlan.String())

	permissive := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields:           ordering.Paths("create_time", "book_id"),
		TieBreaker:       "book_id",
		AllowCrossParent: true,
	})
	allowedPlan, err := permissive.Resolve(ordering.MustParse("create_time"), ordering.ResolveOptions{WildcardParent: true})
	if err != nil {
		panic(err)
	}
	fmt.Println("opt-in allowed:", allowedPlan.String())
	// Output:
	// rejected: true
	// reason: ORDER_BY_CROSS_PARENT_NOT_ALLOWED
	// default best-effort: true create_time desc, book_id
	// opt-in allowed: create_time, book_id
}

func ExampleSort() {
	// Sort structs in memory with NullsLast placement and a deterministic tie-breaker.
	schema := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields: []ordering.FieldSpec{
			{Path: "rating", Type: ordering.TypeInt64, Nulls: ordering.NullsLast},
			{Path: "book_id", Type: ordering.TypeString},
		},
		TieBreaker: "book_id",
	})

	type book struct {
		ID     string
		Rating *int64
	}
	five := int64(5)
	four := int64(4)
	books := []book{
		{ID: "candide", Rating: nil},
		{ID: "les-miserables", Rating: &five},
		{ID: "germinal", Rating: &four},
	}

	plan := schema.MustParse("rating desc")
	err := ordering.Sort(books, plan, func(b book, path string) ordering.Value {
		switch path {
		case "rating":
			if b.Rating == nil {
				return ordering.NullValue()
			}
			return ordering.Int64Value(*b.Rating)
		case "book_id":
			return ordering.StringValue(b.ID)
		default:
			return ordering.NullValue()
		}
	})
	if err != nil {
		panic(err)
	}
	for _, b := range books {
		fmt.Println(b.ID)
	}
	// Output:
	// les-miserables
	// germinal
	// candide
}

func ExampleSort_customComparator() {
	// Override natural comparison per call, such as case-insensitive title sorting.
	schema := ordering.MustNewSchema(ordering.SchemaConfig{
		Fields: []ordering.FieldSpec{
			{Path: "title", Type: ordering.TypeString},
		},
	})

	titles := []string{"les miserables", "Candide", "germinal"}
	plan := schema.MustParse("title")
	err := ordering.Sort(
		titles,
		plan,
		func(s string, _ string) ordering.Value { return ordering.StringValue(s) },
		ordering.SortOptions{
			Comparators: map[string]ordering.ValueComparator{
				"title": func(a, b ordering.Value) int {
					sa, _ := a.AsString()
					sb, _ := b.AsString()
					return strings.Compare(strings.ToLower(sa), strings.ToLower(sb))
				},
			},
		},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(titles)
	// Output:
	// [Candide germinal les miserables]
}
