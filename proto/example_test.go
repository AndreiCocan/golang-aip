package aipproto_test

import (
	"fmt"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/lro"
	"github.com/AndreiCocan/golang-aip/ordering"
	aipproto "github.com/AndreiCocan/golang-aip/proto"
)

func exampleBookFile() protoreflect.FileDescriptor {
	bookOpts := &descriptorpb.MessageOptions{}
	proto.SetExtension(bookOpts, annotations.E_Resource, &annotations.ResourceDescriptor{
		Type:     "library.example.com/Book",
		Pattern:  []string{"publishers/{publisher}/books/{book}"},
		Singular: "book",
		Plural:   "books",
	})

	behaviorOpts := func(bs ...annotations.FieldBehavior) *descriptorpb.FieldOptions {
		o := &descriptorpb.FieldOptions{}
		proto.SetExtension(o, annotations.E_FieldBehavior, bs)
		return o
	}
	uuidOpts := &descriptorpb.FieldOptions{}
	proto.SetExtension(uuidOpts, annotations.E_FieldInfo, &annotations.FieldInfo{
		Format: annotations.FieldInfo_UUID4,
	})

	fdp := &descriptorpb.FileDescriptorProto{
		Name:    new("library/v1/book.proto"),
		Package: new("library.v1"),
		Syntax:  new("proto3"),
		Dependency: []string{
			"google/api/field_behavior.proto",
			"google/api/field_info.proto",
			"google/api/resource.proto",
		},
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name:    new("Book"),
				Options: bookOpts,
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("name"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("name"),
						Options:  behaviorOpts(annotations.FieldBehavior_IDENTIFIER),
					},
					{
						Name:     new("uid"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("uid"),
						Options:  uuidOpts,
					},
					{
						Name:     new("title"),
						Number:   proto.Int32(3),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("title"),
						Options:  behaviorOpts(annotations.FieldBehavior_REQUIRED),
					},
					{
						Name:     new("rating"),
						Number:   proto.Int32(4),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(),
						JsonName: new("rating"),
					},
					{
						Name:     new("create_time"),
						Number:   proto.Int32(5),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("createTime"),
						Options:  behaviorOpts(annotations.FieldBehavior_OUTPUT_ONLY),
					},
					{
						Name:     new("ttl"),
						Number:   proto.Int32(6),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("ttl"),
						Options:  behaviorOpts(annotations.FieldBehavior_INPUT_ONLY),
					},
				},
			},
		},
	}

	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		panic(err)
	}
	return fd
}

func Example() {
	// Convert an aipstatus.Error to google.rpc.Status and decode it back losslessly.
	statusErr := aipstatus.MustNew(
		aipstatus.CodeNotFound,
		"Book was not found.",
		aipstatus.ErrorInfo{
			Reason:   "BOOK_NOT_FOUND",
			Domain:   "library.example.com",
			Metadata: map[string]string{"resource": "publishers/acme/books/les-miserables"},
		},
	)

	pbStatus, err := aipproto.ToStatus(statusErr)
	if err != nil {
		panic(err)
	}
	roundTripped, err := aipproto.FromStatus(pbStatus)
	if err != nil {
		panic(err)
	}
	fmt.Println(roundTripped.Code(), roundTripped.ErrorInfo().Reason)
	// Output:
	// NOT_FOUND BOOK_NOT_FOUND
}

func ExampleFromStatus_ignoreUnknownDetails() {
	// Ignore vendor-specific google.protobuf.Any details when decoding third-party statuses.
	statusErr := aipstatus.MustNew(
		aipstatus.CodeNotFound,
		"Book was not found.",
		aipstatus.ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.example.com"},
	)
	pbStatus, err := aipproto.ToStatus(statusErr)
	if err != nil {
		panic(err)
	}
	extra, err := anypb.New(wrapperspb.String("vendor-extension"))
	if err != nil {
		panic(err)
	}
	pbStatus.Details = append(pbStatus.Details, extra)

	decoded, err := aipproto.FromStatus(pbStatus, aipproto.StatusOptions{
		IgnoreUnknownDetails: true,
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(decoded.Code(), decoded.ErrorInfo().Reason)
	// Output:
	// NOT_FOUND BOOK_NOT_FOUND
}

func ExampleFromFieldMask() {
	// Convert between google.protobuf.FieldMask and validated fields.Mask values.
	mask, err := aipproto.FromFieldMask(&fieldmaskpb.FieldMask{
		Paths: []string{"title", "author.given_name"},
	})
	if err != nil {
		panic(err)
	}
	pbMask := aipproto.ToFieldMask(mask)
	fmt.Println(pbMask.GetPaths())
	// Output:
	// [title author.given_name]
}

func ExampleFieldSchema() {
	// Derive a fields.Schema directly from protobuf google.api.field_behavior annotations.
	bookMD := exampleBookFile().Messages().ByName("Book")
	schema := aipproto.MustFieldSchema(bookMD)

	plan, err := schema.ResolveUpdate(fields.MustParse("title,create_time"))
	if err != nil {
		panic(err)
	}
	fmt.Println("covers title:", plan.Covers("title"), "covers create_time:", plan.Covers("create_time"))
	// Output:
	// covers title: true covers create_time: false
}

func ExampleFieldSchema_camelCaseAliases() {
	// Enable CamelCaseAliases to accept JSON lowerCamelCase field masks on protobuf schemas.
	bookMD := exampleBookFile().Messages().ByName("Book")
	schema := aipproto.MustFieldSchema(bookMD, aipproto.FieldSchemaOptions{
		CamelCaseAliases: true,
	})

	plan, err := schema.ResolveRead(fields.MustParse("title,createTime"))
	if err != nil {
		panic(err)
	}
	paths := make([]string, 0)
	for p := range plan.Paths() {
		paths = append(paths, p.String())
	}
	fmt.Println(paths)
	// Output:
	// [title create_time]
}

func ExampleFilterSchema() {
	// Derive a typed filtering.Schema directly from a protobuf message descriptor.
	bookMD := exampleBookFile().Messages().ByName("Book")
	schema := aipproto.MustFilterSchema(bookMD)

	f := schema.MustParse(`title = "Les Miserables" AND rating >= 4`)
	matched, err := f.Evaluate(filtering.MapResolver{
		"title":  "Les Miserables",
		"rating": int64(5),
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("matched:", matched)
	// Output:
	// matched: true
}

func ExampleOrderSchema() {
	// Derive an ordering.Schema from a protobuf descriptor with explicit sortable fields and null order.
	bookMD := exampleBookFile().Messages().ByName("Book")
	schema := aipproto.MustOrderSchema(
		bookMD,
		aipproto.OrderSchemaOptions{
			Fields:       []string{"title", "rating"},
			DefaultOrder: "title",
			Nulls:        map[string]ordering.NullsOrder{"rating": ordering.NullsLast},
		},
	)
	plan, err := schema.Parse("rating desc")
	if err != nil {
		panic(err)
	}
	fmt.Println(plan.String())
	// Output:
	// rating desc
}

func ExampleExtractResource() {
	// Extract google.api.resource annotations and index descriptors in a ResourceRegistry.
	fd := exampleBookFile()
	bookMD := fd.Messages().ByName("Book")

	desc, ok, err := aipproto.ExtractResource(bookMD)
	if err != nil {
		panic(err)
	}
	reg := aipproto.MustNewResourceRegistry([]protoreflect.FileDescriptor{fd})
	lookedUp, found := reg.Lookup(desc.Type())
	fmt.Println(ok, found, desc.Type().String(), lookedUp.Plural())
	// Output:
	// true true library.example.com/Book books
}

func ExampleClearOutputOnly() {
	// Clear OUTPUT_ONLY fields on incoming requests and INPUT_ONLY fields on outgoing responses.
	bookMD := exampleBookFile().Messages().ByName("Book")
	msg := dynamicpb.NewMessage(bookMD)
	msg.Set(bookMD.Fields().ByName("title"), protoreflect.ValueOfString("Les Miserables"))
	msg.Set(bookMD.Fields().ByName("create_time"), protoreflect.ValueOfString("2026-01-01T00:00:00Z"))
	msg.Set(bookMD.Fields().ByName("ttl"), protoreflect.ValueOfString("3600s"))

	if err := aipproto.ClearOutputOnly(msg); err != nil {
		panic(err)
	}
	if err := aipproto.ClearInputOnly(msg); err != nil {
		panic(err)
	}
	fmt.Println("title:", msg.Get(bookMD.Fields().ByName("title")).String())
	fmt.Println("create_time cleared:", !msg.Has(bookMD.Fields().ByName("create_time")))
	fmt.Println("ttl cleared:", !msg.Has(bookMD.Fields().ByName("ttl")))
	// Output:
	// title: Les Miserables
	// create_time cleared: true
	// ttl cleared: true
}

func ExampleNormalizeFieldFormats() {
	// Validate and canonicalize google.api.field_info format annotations (such as UUID4).
	bookMD := exampleBookFile().Messages().ByName("Book")
	msg := dynamicpb.NewMessage(bookMD)
	msg.Set(bookMD.Fields().ByName("uid"), protoreflect.ValueOfString("550E8400-E29B-41D4-A716-446655440000"))

	if err := aipproto.NormalizeFieldFormats(msg); err != nil {
		panic(err)
	}
	fmt.Println(msg.Get(bookMD.Fields().ByName("uid")).String())
	// Output:
	// 550e8400-e29b-41d4-a716-446655440000
}

func ExamplePruneToReadPlan() {
	// Strip unselected fields from a response message to honor a caller's read mask.
	msg := &errdetails.ResourceInfo{
		ResourceType: "library.example.com/Book",
		ResourceName: "publishers/acme/books/les-miserables",
		Owner:        "publishers/acme",
		Description:  "Classic novel.",
	}
	schema := aipproto.MustFieldSchema(msg.ProtoReflect().Descriptor())
	plan, err := schema.ResolveRead(fields.MustParse("resource_name,description"))
	if err != nil {
		panic(err)
	}
	if err := aipproto.PruneToReadPlan(msg, plan); err != nil {
		panic(err)
	}
	fmt.Println(msg.GetResourceName(), "|", msg.GetOwner(), "|", msg.GetDescription())
	// Output:
	// publishers/acme/books/les-miserables |  | Classic novel.
}

func ExampleToOperation() {
	// Round-trip lro.Operation and google.longrunning.Operation using proto Any payload helpers.
	resp, err := aipproto.MarshalPayload(wrapperspb.String("publishers/acme/books/les-miserables"))
	if err != nil {
		panic(err)
	}
	pbOp, err := aipproto.ToOperation(lro.Operation{
		Name:     "publishers/acme/operations/op-1",
		Done:     true,
		Response: resp,
	})
	if err != nil {
		panic(err)
	}
	op, err := aipproto.FromOperation(pbOp)
	if err != nil {
		panic(err)
	}
	var out wrapperspb.StringValue
	if err := aipproto.UnmarshalPayload(op.Response, &out); err != nil {
		panic(err)
	}
	fmt.Println(op.Name, op.Done, out.GetValue())
	// Output:
	// publishers/acme/operations/op-1 true publishers/acme/books/les-miserables
}

func ExampleApplyUpdate_workflow() {
	// Resolve and apply a masked update atomically while ignoring unmasked and OUTPUT_ONLY fields.
	bookMD := exampleBookFile().Messages().ByName("Book")
	schema := aipproto.MustFieldSchema(bookMD)

	stored := dynamicpb.NewMessage(bookMD)
	stored.Set(bookMD.Fields().ByName("name"), protoreflect.ValueOfString("publishers/acme/books/les-miserables"))
	stored.Set(bookMD.Fields().ByName("title"), protoreflect.ValueOfString("Original Title"))
	stored.Set(bookMD.Fields().ByName("rating"), protoreflect.ValueOfInt64(4))
	stored.Set(bookMD.Fields().ByName("create_time"), protoreflect.ValueOfString("2026-01-01T00:00:00Z"))

	incoming := dynamicpb.NewMessage(bookMD)
	incoming.Set(bookMD.Fields().ByName("title"), protoreflect.ValueOfString("Les Miserables"))
	incoming.Set(bookMD.Fields().ByName("rating"), protoreflect.ValueOfInt64(1))
	incoming.Set(bookMD.Fields().ByName("create_time"), protoreflect.ValueOfString("tampered"))

	mask := &fieldmaskpb.FieldMask{Paths: []string{"title", "create_time"}}
	plan, err := aipproto.ApplyUpdate(schema, stored, incoming, mask)
	if err != nil {
		panic(err)
	}
	var paths []string
	for p := range plan.Paths() {
		paths = append(paths, p.String())
	}
	fmt.Println("updated paths:", paths)
	fmt.Println("title:", stored.Get(bookMD.Fields().ByName("title")).String())
	fmt.Println("rating unchanged:", stored.Get(bookMD.Fields().ByName("rating")).Int())
	fmt.Println("create_time preserved:", stored.Get(bookMD.Fields().ByName("create_time")).String())
	// Output:
	// updated paths: [title]
	// title: Les Miserables
	// rating unchanged: 4
	// create_time preserved: 2026-01-01T00:00:00Z
}
