# github.com/AndreiCocan/golang-aip/proto

`package aipproto` adapts Protocol Buffer messages, well-known types, and `google.api` / `google.longrunning` descriptor annotations to the transport-agnostic core packages in `golang-aip`.

## Installation

Requires Go 1.26.0 or later.

```bash
go get github.com/AndreiCocan/golang-aip/proto
```

## Overview

`aipproto` bridges generated protobuf types and descriptors with core domain primitives:

- **Status errors**: Lossless bidirectional conversion between `*aipstatus.Error` and `*statuspb.Status` (`ToStatus`, `FromStatus`, `ToDetailProto`, `FromDetailProto`).
- **Field masks and atomic updates**: Convert `*fieldmaskpb.FieldMask` (`FromFieldMask`, `ToFieldMask`), resolve and apply masked partial updates while enforcing `OUTPUT_ONLY`, `IMMUTABLE`, and `REQUIRED` (`ResolveUpdate`, `ApplyUpdate`, `MergeUpdate`), and prune response messages (`PruneToReadPlan`).
- **Descriptor-driven schemas**: Derive immutable `*fields.Schema`, `*filtering.Schema`, and `*ordering.Schema` directly from protobuf message descriptors (`FieldSchema`, `FilterSchema`, `OrderSchema`).
- **Resource descriptors and references**: Extract `google.api.resource`, `google.api.resource_definition`, and `google.api.resource_reference` annotations into an immutable `*ResourceRegistry` (`ExtractResource`, `ExtractResourceDefinitions`, `ExtractResourceReference`, `NewResourceRegistry`).
- **Field behaviors and formats**: Recursively clear `OUTPUT_ONLY` / `INPUT_ONLY` fields (`ClearOutputOnly`, `ClearInputOnly`) and validate or normalize `google.api.field_info` string formats and `referenced_types` (`ValidateFieldFormats`, `NormalizeFieldFormats`).
- **Long-running operations**: Convert between `lro.Operation` and `*longrunningpb.Operation`, pack/unpack typed `google.protobuf.Any` payloads (`MarshalPayload`, `UnmarshalPayload`), and inspect `google.longrunning.operation_info` annotations (`ExtractOperationInfo`).

All descriptor-derived registries and option structs are safe for concurrent read access. Message-mutating helpers (`ApplyUpdate`, `MergeUpdate`, `PruneToReadPlan`, `ClearOutputOnly`, `ClearInputOnly`, `NormalizeFieldFormats`) require exclusive access to the target message.

## Recipes

### Status Conversion (`ToStatus` / `FromStatus`)

Convert a domain-scoped `*aipstatus.Error` into a `google.rpc.Status` protobuf message and decode it back with full detail fidelity:

```go
package main

import (
	"fmt"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	aipproto "github.com/AndreiCocan/golang-aip/proto"
)

func statusRoundTrip() error {
	domain := aipstatus.MustNewDomain("library.example.com")
	statusErr := domain.NotFound(
		"BOOK_NOT_FOUND",
		"Book was not found.",
		aipstatus.Options{
			Metadata: map[string]string{
				"resource": "publishers/acme/books/les-miserables",
			},
			Details: []aipstatus.Detail{
				aipstatus.ResourceInfo{
					ResourceType: "library.example.com/Book",
					ResourceName: "publishers/acme/books/les-miserables",
				},
			},
		},
	)

	pbStatus, err := aipproto.ToStatus(statusErr)
	if err != nil {
		return err
	}

	decoded, err := aipproto.FromStatus(pbStatus)
	if err != nil {
		return err
	}

	// Set IgnoreUnknownDetails when decoding statuses from third-party services
	// that attach non-standard google.protobuf.Any details.
	_, err = aipproto.FromStatus(pbStatus, aipproto.StatusOptions{
		IgnoreUnknownDetails: true,
	})
	if err != nil {
		return err
	}

	fmt.Println(decoded.Code(), decoded.ErrorInfo().Reason)
	return nil
}
```

### Atomic Partial Updates (`ResolveUpdate` / `ApplyUpdate`)

Derive a `*fields.Schema` from your resource descriptor once at startup, then resolve and apply masked updates atomically. `ApplyUpdate` wires `PopulatedFunc`, `TruthyFunc`, and `ChangedFunc` automatically: it strips `OUTPUT_ONLY` fields, rejects modifications to `IMMUTABLE` fields, enforces `REQUIRED` fields, and leaves `dst` untouched if any validation fails.

```go
package library

import (
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/AndreiCocan/golang-aip/fields"
	aipproto "github.com/AndreiCocan/golang-aip/proto"
)

func updateBook(
	schema *fields.Schema,
	stored, incoming proto.Message,
	updateMask *fieldmaskpb.FieldMask,
	allowMissing bool,
) (*fields.UpdatePlan, error) {
	opts := aipproto.UpdateOptions{
		ErrorDomain: "library.example.com",
		Field:       "update_mask",
	}

	// Use ResolveUpdate when you only need the validated plan (for example,
	// to pass directly to postgres.Table.UpdateSet without mutating a message).
	if allowMissing {
		opts.AllowMissingCreate = true
		return aipproto.ResolveUpdate(schema, stored, incoming, updateMask, opts)
	}

	// ApplyUpdate validates the update plan completely before mutating stored.
	return aipproto.ApplyUpdate(schema, stored, incoming, updateMask, opts)
}
```

To enforce response field masks on read RPCs, pair `schema.ResolveRead` with `aipproto.PruneToReadPlan`:

```go
func pruneBookResponse(schema *fields.Schema, book proto.Message, readMask fields.Mask) error {
	plan, err := schema.ResolveRead(readMask)
	if err != nil {
		return err
	}
	return aipproto.PruneToReadPlan(book, plan)
}
```

### Descriptor-Driven Schemas (`FieldSchema` / `FilterSchema` / `OrderSchema`)

Construct all three core schemas once at service startup from the `Book` message descriptor:

```go
package library

import (
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"
	aipproto "github.com/AndreiCocan/golang-aip/proto"
)

type BookSchemas struct {
	Fields *fields.Schema
	Filter *filtering.Schema
	Order  *ordering.Schema
}

func NewBookSchemas(bookMD protoreflect.MessageDescriptor) BookSchemas {
	return BookSchemas{
		Fields: aipproto.MustFieldSchema(bookMD),
		Filter: aipproto.MustFilterSchema(bookMD, aipproto.FilterSchemaOptions{
			MaxDepth: 4,
		}),
		Order: aipproto.MustOrderSchema(bookMD, aipproto.OrderSchemaOptions{
			Fields:       []string{"title", "rating", "create_time"},
			DefaultOrder: "create_time desc",
			TieBreaker:   "name",
			Nulls: map[string]ordering.NullsOrder{
				"rating": ordering.NullsLast,
			},
		}),
	}
}
```

Set `CamelCaseAliases: true` (`FieldSchemaOptions.CamelCaseAliases`, `FilterSchemaOptions.Schema.CamelCaseAliases`, and `OrderSchemaOptions.CamelCaseAliases`) when HTTP/JSON clients send `lowerCamelCase` field names and you want them canonicalized to protobuf `snake_case` paths.

### Resource Annotations and Registry (`ExtractResource` / `NewResourceRegistry`)

Extract `google.api.resource` metadata and build a concurrency-safe `*aipproto.ResourceRegistry` from your compiled proto file descriptors to validate resource names and resolve `google.api.resource_reference` fields:

```go
package library

import (
	"fmt"

	"google.golang.org/protobuf/reflect/protoreflect"

	aipproto "github.com/AndreiCocan/golang-aip/proto"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func buildRegistry(bookFile protoreflect.FileDescriptor) (*aipproto.ResourceRegistry, error) {
	bookMD := bookFile.Messages().ByName("Book")

	desc, ok, err := aipproto.ExtractResource(bookMD, aipproto.ResourceOptions{
		ErrorDomain: "library.example.com",
	})
	if err != nil {
		return nil, err
	}
	if ok {
		fmt.Println("resource:", desc.Type(), "plural:", desc.Plural())
	}

	reg, err := aipproto.NewResourceRegistry(
		[]protoreflect.FileDescriptor{bookFile},
		aipproto.ResourceOptions{ErrorDomain: "library.example.com"},
	)
	if err != nil {
		return nil, err
	}

	// Resolve a resource_reference field (such as Book.author) into its candidate patterns.
	authorField := bookMD.Fields().ByName("author")
	if ref, hasRef, err := aipproto.ExtractResourceReference(authorField); err != nil {
		return nil, err
	} else if hasRef {
		patterns, err := reg.ResolveReference(ref)
		if err != nil {
			return nil, err
		}
		fmt.Println("author patterns:", len(patterns))
	}

	// Look up descriptors by canonical resource type.
	bookType := resourcename.MustParseResourceType("library.example.com/Book")
	_, _ = reg.Lookup(bookType)
	return reg, nil
}
```

### Field Behavior Clearing and Format Normalization (`ClearOutputOnly` / `NormalizeFieldFormats`)

Strip client-supplied `OUTPUT_ONLY` fields and normalize `google.api.field_info` formats (RFC 4122 lowercase UUID4, condensed IPv4, RFC 5952 compressed IPv6, and `referenced_types` on `google.protobuf.Any`) on incoming write requests, then clear `INPUT_ONLY` fields before returning responses:

```go
package library

import (
	"google.golang.org/protobuf/proto"

	aipproto "github.com/AndreiCocan/golang-aip/proto"
)

func sanitizeIncomingBook(book proto.Message) error {
	if err := aipproto.ClearOutputOnly(book); err != nil {
		return err
	}
	return aipproto.NormalizeFieldFormats(book, aipproto.FieldInfoOptions{
		ErrorDomain: "library.example.com",
	})
}

func sanitizeOutgoingBook(book proto.Message) error {
	return aipproto.ClearInputOnly(book)
}
```

`NormalizeFieldFormats` validates every field before writing; if any field fails validation, the message is left unmodified and a single `*aipstatus.Error` (`INVALID_ARGUMENT`) with all field violations is returned.

### Long-Running Operations (`ToOperation` / `FromOperation` / `MarshalPayload`)

Serialize protobuf metadata and responses into `*lro.Payload` values and convert between transport-agnostic `lro.Operation` structs and `google.longrunning.Operation` messages:

```go
package library

import (
	"cloud.google.com/go/longrunning/autogen/longrunningpb"
	"google.golang.org/protobuf/proto"

	"github.com/AndreiCocan/golang-aip/lro"
	aipproto "github.com/AndreiCocan/golang-aip/proto"
)

func encodeCompletedOperation(opName string, book proto.Message) (*longrunningpb.Operation, error) {
	payload, err := aipproto.MarshalPayload(book)
	if err != nil {
		return nil, err
	}
	return aipproto.ToOperation(lro.Operation{
		Name:     opName,
		Done:     true,
		Response: payload,
	})
}

func decodeOperationResponse(pbOp *longrunningpb.Operation, dst proto.Message) (lro.Operation, error) {
	op, err := aipproto.FromOperation(pbOp)
	if err != nil {
		return lro.Operation{}, err
	}
	if op.Done && op.Response != nil {
		if err := aipproto.UnmarshalPayload(op.Response, dst); err != nil {
			return lro.Operation{}, err
		}
	}
	return op, nil
}
```
