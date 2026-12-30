package unreachable_test

import (
	"errors"
	"fmt"
	"strings"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/unreachable"
)

func Example() {
	// The zero Tracker records deduplicated AIP-217 unreachable resource names in sorted order.
	var tr unreachable.Tracker
	_ = tr.Add("publishers/acme/books/les-miserables")
	_ = tr.Add("publishers/hachette/books/candide")
	fmt.Println(tr.List())
	// Output:
	// [publishers/acme/books/les-miserables publishers/hachette/books/candide]
}

func ExampleTracker_subsumption() {
	// Recording an unreachable parent subsumes any already-recorded child resources under it.
	var tr unreachable.Tracker
	_ = tr.Add("publishers/acme/books/les-miserables")
	_ = tr.Add("publishers/acme")
	fmt.Println(tr.List())
	// Output:
	// [publishers/acme]
}

func ExampleNewTracker_upScope() {
	// Collapse repeated child failures under the same parent once UpScopeThreshold is reached.
	tr := unreachable.MustNewTracker(unreachable.Config{
		RequestParent: "publishers/-",
		UpScope: func(name string) (string, bool) {
			parts := strings.Split(name, "/")
			if len(parts) <= 2 {
				return "", false
			}
			return strings.Join(parts[:len(parts)-2], "/"), true
		},
		UpScopeThreshold: 2,
	})

	_ = tr.Add("publishers/acme/books/les-miserables")
	_ = tr.Add("publishers/acme/books/germinal")
	_ = tr.Add("publishers/hachette/books/candide")
	fmt.Println(tr.List())
	// Output:
	// [publishers/acme publishers/hachette/books/candide]
}

func ExampleNewTracker_maxUnreachable() {
	// Cap the number of retained unreachable names per response and report truncation.
	tr := unreachable.MustNewTracker(unreachable.Config{
		RequestParent:  "publishers/-",
		MaxUnreachable: 2,
	})

	_ = tr.Add("publishers/acme/books/les-miserables")
	_ = tr.Add("publishers/acme/books/germinal")
	_ = tr.Add("publishers/hachette/books/candide")
	fmt.Println("count:", len(tr.List()), "truncated:", tr.Truncated())
	// Output:
	// count: 2 truncated: true
}

func ExampleNewTracker_returnPartialSuccess() {
	// Concrete parents reject return_partial_success=true; disabling partial success fails fast on Add.
	allowPartial := true
	_, err := unreachable.NewTracker(unreachable.Config{
		RequestParent:        "publishers/acme",
		ReturnPartialSuccess: &allowPartial,
	})
	fmt.Println("concrete parent rejected:", errors.Is(err, unreachable.ErrPartialSuccessNotSupported))

	denyPartial := false
	strict := unreachable.MustNewTracker(unreachable.Config{
		RequestParent:        "publishers/-",
		ReturnPartialSuccess: &denyPartial,
	})
	addErr := strict.Add("publishers/acme/books/les-miserables")
	fmt.Println("fail-fast code:", aipstatus.CodeOf(addErr))
	// Output:
	// concrete parent rejected: true
	// fail-fast code: UNAVAILABLE
}

func Example_workflow() {
	// Track partial failures in a cross-parent ListBooks request with up-scoping and a response cap.
	allowPartial := true
	tr := unreachable.MustNewTracker(unreachable.Config{
		RequestParent:        "publishers/-",
		ReturnPartialSuccess: &allowPartial,
		MaxUnreachable:       10,
		UpScope: func(name string) (string, bool) {
			parts := strings.Split(name, "/")
			if len(parts) <= 2 {
				return "", false
			}
			return strings.Join(parts[:len(parts)-2], "/"), true
		},
		UpScopeThreshold: 2,
	})

	_ = tr.Add("publishers/acme/books/les-miserables")
	_ = tr.Add("publishers/acme/books/germinal")
	_ = tr.Add("publishers/hachette/books/candide")

	fmt.Println("unreachable:", tr.List())
	fmt.Println("truncated:", tr.Truncated())
	// Output:
	// unreachable: [publishers/acme publishers/hachette/books/candide]
	// truncated: false
}
