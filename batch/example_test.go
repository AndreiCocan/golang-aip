package batch_test

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/batch"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/lro"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func Example() {
	// Policy.Get deduplicates storage fetches while preserving the caller's exact order and duplicates (AIP-231).
	type book struct {
		Name  string
		Title string
	}

	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	policy := batch.MustNewPolicy[book](batch.PolicyConfig{Pattern: bookPat})

	books, err := policy.Get(
		context.Background(),
		batch.GetRequest{
			Parent: "publishers/acme",
			Names: []string{
				"publishers/acme/books/candide",
				"publishers/acme/books/les-miserables",
				"publishers/acme/books/candide",
			},
		},
		func(_ context.Context, plan batch.GetPlan) ([]book, error) {
			store := map[string]book{
				"publishers/acme/books/les-miserables": {Name: "publishers/acme/books/les-miserables", Title: "Les Miserables"},
				"publishers/acme/books/candide":        {Name: "publishers/acme/books/candide", Title: "Candide"},
			}
			out := make([]book, 0, len(plan.UniqueNames()))
			for _, name := range plan.UniqueNames() {
				out = append(out, store[name])
			}
			return out, nil
		},
		func(b book) string { return b.Name },
	)
	if err != nil {
		panic(err)
	}

	for _, b := range books {
		fmt.Println(b.Name, b.Title)
	}
	// Output:
	// publishers/acme/books/candide Candide
	// publishers/acme/books/les-miserables Les Miserables
	// publishers/acme/books/candide Candide
}

func ExamplePolicy_ValidateCreate() {
	// Reconcile hoisted batch-level parent and validate_only flags across child create items (AIP-233).
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	policy := batch.MustNewPolicy[string](batch.PolicyConfig{
		Pattern:         bookPat,
		ResourceIDField: "book_id",
	})

	plan, err := policy.ValidateCreate(batch.CreateRequest[string]{
		Parent:       "publishers/acme",
		ValidateOnly: fields.Set(true),
		Requests: []batch.CreateItem[string]{
			{ResourceID: "les-miserables", Resource: "Les Miserables"},
			{ResourceID: "candide", Resource: "Candide"},
		},
	})
	if err != nil {
		panic(err)
	}

	fmt.Println("count:", plan.Len())
	fmt.Println("all validate_only:", plan.AllValidateOnly())
	fmt.Println("first parent:", plan.Items[0].Parent)
	// Output:
	// count: 2
	// all validate_only: true
	// first parent: publishers/acme
}

func ExamplePolicy_ValidateUpdate() {
	// Propagate a hoisted update_mask to every child item and validate target resource names (AIP-234).
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	policy := batch.MustNewPolicy[string](batch.PolicyConfig{Pattern: bookPat})

	plan, err := policy.ValidateUpdate(batch.UpdateRequest[string]{
		Parent:     "publishers/acme",
		UpdateMask: fields.MustParse("title"),
		Requests: []batch.UpdateItem[string]{
			{Name: "publishers/acme/books/les-miserables", Resource: "Les Miserables (Revised)", ETag: `W/"1"`},
		},
	})
	if err != nil {
		panic(err)
	}

	fmt.Println("target:", plan.Items[0].Name)
	fmt.Println("mask:", plan.Items[0].UpdateMask.String())
	fmt.Println("etag:", plan.Items[0].ETag)
	// Output:
	// target: publishers/acme/books/les-miserables
	// mask: title
	// etag: W/"1"
}

func ExamplePolicy_Delete() {
	// Validate batch delete targets and propagate hoisted force flags to each child item (AIP-235).
	bookPat := resourcename.MustCompile("publishers/{publisher}/books/{book}")
	policy := batch.MustNewPolicy[string](batch.PolicyConfig{Pattern: bookPat})

	err := policy.Delete(
		context.Background(),
		batch.DeleteRequest{
			Parent: "publishers/acme",
			Names:  []string{"publishers/acme/books/les-miserables", "publishers/acme/books/candide"},
			Force:  fields.Set(true),
		},
		func(_ context.Context, plan batch.DeletePlan) error {
			fmt.Println("deleted:", len(plan.Names()))
			fmt.Println("force:", plan.Items[0].Force)
			return nil
		},
	)
	if err != nil {
		panic(err)
	}
	// Output:
	// deleted: 2
	// force: true
}

func ExampleRunPartial() {
	// Execute an async batch with partial success and record per-item failures in LRO metadata.
	ctx := context.Background()
	mgr := lro.MustNewManager(lro.NewMemoryStore())
	domain := aipstatus.MustNewDomain("library.example.com")

	op, err := mgr.Start(ctx, lro.StartRequest{
		Parent:      "publishers/acme",
		OperationID: "batch-create-1",
	})
	if err != nil {
		panic(err)
	}

	res, err := batch.RunPartial(
		ctx,
		[]string{"les-miserables", "duplicate", "candide"},
		func(_ context.Context, _ int, id string) (string, error) {
			if id == "duplicate" {
				return "", domain.AlreadyExists("BOOK_ALREADY_EXISTS", "Book already exists.")
			}
			return "publishers/acme/books/" + id, nil
		},
		batch.PartialOptions{MetadataType: "BatchCreateBooksOperationMetadata"},
	)
	if err != nil {
		panic(err)
	}

	done, err := batch.CompleteOperation(
		ctx,
		mgr,
		op.Name,
		res,
		func(names []string) (*lro.Payload, error) {
			data, err := json.Marshal(names)
			if err != nil {
				return nil, err
			}
			return &lro.Payload{TypeURL: "library.example.com/BatchCreateBooksResponse", Data: data}, nil
		},
		func(meta batch.PartialMetadata) (*lro.Payload, error) {
			data, err := json.Marshal(map[string]int{
				"total":     meta.TotalRequests,
				"succeeded": meta.SucceededCount,
				"failed":    meta.FailedCount,
			})
			if err != nil {
				return nil, err
			}
			return &lro.Payload{TypeURL: "library.example.com/BatchCreateBooksOperationMetadata", Data: data}, nil
		},
	)
	if err != nil {
		panic(err)
	}

	fmt.Println("succeeded:", done.Succeeded())
	fmt.Println("partial failures:", res.HasPartialFailures())
	fmt.Println("response:", string(done.Response.Data))
	fmt.Println("metadata:", string(done.Metadata.Data))
	// Output:
	// succeeded: true
	// partial failures: true
	// response: ["publishers/acme/books/les-miserables","publishers/acme/books/candide"]
	// metadata: {"failed":1,"succeeded":2,"total":3}
}

func ExampleCompleteOperation_allFailed() {
	// When every item in a partial batch fails, CompleteOperation fails the operation with ABORTED.
	ctx := context.Background()
	mgr := lro.MustNewManager(lro.NewMemoryStore())
	domain := aipstatus.MustNewDomain("library.example.com")

	op, err := mgr.Start(ctx, lro.StartRequest{
		Parent:      "publishers/acme",
		OperationID: "batch-create-all-failed",
	})
	if err != nil {
		panic(err)
	}

	res, err := batch.RunPartial(
		ctx,
		[]string{"les-miserables", "candide"},
		func(_ context.Context, _ int, _ string) (string, error) {
			return "", domain.AlreadyExists("BOOK_ALREADY_EXISTS", "Book already exists.")
		},
		batch.PartialOptions{MetadataType: "BatchCreateBooksOperationMetadata"},
	)
	if err != nil {
		panic(err)
	}

	done, err := batch.CompleteOperation(
		ctx,
		mgr,
		op.Name,
		res,
		func([]string) (*lro.Payload, error) { return &lro.Payload{}, nil },
		func(meta batch.PartialMetadata) (*lro.Payload, error) {
			data, err := json.Marshal(map[string]int{"failed": meta.FailedCount})
			if err != nil {
				return nil, err
			}
			return &lro.Payload{TypeURL: "library.example.com/BatchCreateBooksOperationMetadata", Data: data}, nil
		},
	)
	if err != nil {
		panic(err)
	}

	fmt.Println("all failed:", res.AllFailed())
	fmt.Println("op succeeded:", done.Succeeded())
	fmt.Println("op error code:", aipstatus.CodeOf(done.Error))
	// Output:
	// all failed: true
	// op succeeded: false
	// op error code: ABORTED
}
