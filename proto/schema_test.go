package aipproto

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/filtering"
	"github.com/AndreiCocan/golang-aip/ordering"

	_ "google.golang.org/protobuf/types/known/anypb"
	_ "google.golang.org/protobuf/types/known/durationpb"
	_ "google.golang.org/protobuf/types/known/emptypb"
	_ "google.golang.org/protobuf/types/known/fieldmaskpb"
	_ "google.golang.org/protobuf/types/known/structpb"
	_ "google.golang.org/protobuf/types/known/timestamppb"
	_ "google.golang.org/protobuf/types/known/wrapperspb"
)

func buildSchemaTestFile(tb testing.TB) protoreflect.FileDescriptor {
	tb.Helper()
	fdp := &descriptorpb.FileDescriptorProto{
		Name:    new("test/schema.proto"),
		Package: new("schema.v1"),
		Syntax:  new("proto3"),
		Dependency: []string{
			"google/api/field_behavior.proto",
			"google/protobuf/timestamp.proto",
			"google/protobuf/duration.proto",
			"google/protobuf/struct.proto",
			"google/protobuf/any.proto",
			"google/protobuf/wrappers.proto",
		},
		EnumType: []*descriptorpb.EnumDescriptorProto{
			{
				Name: new("State"),
				Value: []*descriptorpb.EnumValueDescriptorProto{
					{Name: new("STATE_UNSPECIFIED"), Number: proto.Int32(0)},
					{Name: new("ACTIVE"), Number: proto.Int32(1)},
					{Name: new("DELETED"), Number: proto.Int32(2)},
				},
			},
		},
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: new("EmptyMsg"),
			},
			{
				Name: new("Node"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("id"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("id"),
					},
					{
						Name:     new("next"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".schema.v1.Node"),
						JsonName: new("next"),
					},
				},
			},
			{
				Name: new("Resource"),
				OneofDecl: []*descriptorpb.OneofDescriptorProto{
					{Name: new("choice")},
					{Name: new("_opt_count")},
				},
				NestedType: []*descriptorpb.DescriptorProto{
					{
						Name:    new("LabelsEntry"),
						Options: &descriptorpb.MessageOptions{MapEntry: new(true)},
						Field: []*descriptorpb.FieldDescriptorProto{
							{
								Name:     new("key"),
								Number:   proto.Int32(1),
								Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
								Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
								JsonName: new("key"),
							},
							{
								Name:     new("value"),
								Number:   proto.Int32(2),
								Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
								Type:     descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(),
								JsonName: new("value"),
							},
						},
					},
				},
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("title"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("title"),
					},
					{
						Name:     new("state"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_ENUM.Enum(),
						TypeName: new(".schema.v1.State"),
						JsonName: new("state"),
					},
					{
						Name:     new("create_time"),
						Number:   proto.Int32(3),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".google.protobuf.Timestamp"),
						JsonName: new("createTime"),
					},
					{
						Name:     new("ttl"),
						Number:   proto.Int32(4),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".google.protobuf.Duration"),
						JsonName: new("ttl"),
					},
					{
						Name:     new("extra"),
						Number:   proto.Int32(5),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".google.protobuf.Struct"),
						JsonName: new("extra"),
					},
					{
						Name:     new("payload"),
						Number:   proto.Int32(6),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".google.protobuf.Any"),
						JsonName: new("payload"),
					},
					{
						Name:     new("wrapped_score"),
						Number:   proto.Int32(7),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".google.protobuf.DoubleValue"),
						JsonName: new("wrappedScore"),
					},
					{
						Name:     new("labels"),
						Number:   proto.Int32(8),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".schema.v1.Resource.LabelsEntry"),
						JsonName: new("labels"),
					},
					{
						Name:     new("tags"),
						Number:   proto.Int32(9),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("tags"),
					},
					{
						Name:       new("choice_a"),
						Number:     proto.Int32(10),
						Label:      descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:       descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						OneofIndex: proto.Int32(0),
						JsonName:   new("choiceA"),
					},
					{
						Name:           new("opt_count"),
						Number:         proto.Int32(11),
						Label:          descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:           descriptorpb.FieldDescriptorProto_TYPE_UINT64.Enum(),
						OneofIndex:     proto.Int32(1),
						Proto3Optional: new(true),
						JsonName:       new("optCount"),
					},
					{
						Name:     new("root_node"),
						Number:   proto.Int32(12),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".schema.v1.Node"),
						JsonName: new("rootNode"),
					},
				},
			},
		},
	}
	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		tb.Fatalf("NewFile(schema) error = %v", err)
	}
	return fd
}

func TestFieldSchema(t *testing.T) {
	fd := buildSchemaTestFile(t)
	resMD := fd.Messages().ByName("Resource")
	nodeMD := fd.Messages().ByName("Node")
	emptyMD := fd.Messages().ByName("EmptyMsg")

	s := MustFieldSchema(resMD)
	checks := []struct {
		path  string
		kind  fields.Kind
		oneof string
	}{
		{path: "title", kind: fields.KindScalar},
		{path: "create_time", kind: fields.KindScalar},
		{path: "ttl", kind: fields.KindScalar},
		{path: "extra", kind: fields.KindScalar},
		{path: "payload", kind: fields.KindScalar},
		{path: "wrapped_score", kind: fields.KindScalar},
		{path: "labels", kind: fields.KindMap},
		{path: "tags", kind: fields.KindRepeated},
		{path: "choice_a", kind: fields.KindScalar, oneof: "choice"},
		{path: "opt_count", kind: fields.KindScalar, oneof: ""},
		{path: "root_node", kind: fields.KindMessage},
		{path: "root_node.id", kind: fields.KindScalar},
		{path: "root_node.next", kind: fields.KindMessage},
	}
	for _, c := range checks {
		f, ok := s.Lookup(c.path)
		if !ok {
			t.Fatalf("Lookup(%q) not found", c.path)
		}
		if f.Kind() != c.kind {
			t.Errorf("%s kind = %v, want %v", c.path, f.Kind(), c.kind)
		}
		if f.OneofGroup() != c.oneof {
			t.Errorf("%s oneof = %q, want %q", c.path, f.OneofGroup(), c.oneof)
		}
	}

	if _, ok := s.Lookup("root_node.next.id"); ok {
		t.Errorf("self-referential Node cycle should not expand infinitely")
	}

	nodeSchema := MustFieldSchema(nodeMD)
	if _, ok := nodeSchema.Lookup("next.id"); ok {
		t.Errorf("direct self-cycle Node.next.id should not expand")
	}

	shallow := MustFieldSchema(resMD, FieldSchemaOptions{MaxDepth: 1})
	if _, ok := shallow.Lookup("root_node.id"); ok {
		t.Errorf("FieldSchemaOptions{MaxDepth: 1} should not expand nested fields")
	}
	if _, err := FieldSchema(resMD, FieldSchemaOptions{MaxDepth: 0}); err != nil {
		t.Errorf("FieldSchema(depth=0) error = %v, want nil (default depth)", err)
	}

	camelSchema := MustFieldSchema(resMD, FieldSchemaOptions{CamelCaseAliases: true})
	if !camelSchema.CamelCaseAliases() {
		t.Errorf("FieldSchema(CamelCaseAliases: true).CamelCaseAliases() = false, want true")
	}
	if f, ok := camelSchema.Lookup("createTime"); !ok || f.Path() != "create_time" {
		t.Errorf("camelSchema.Lookup(createTime) = (%v, %v), want create_time", f, ok)
	}
	if f, ok := camelSchema.Lookup("rootNode.id"); !ok || f.Path() != "root_node.id" {
		t.Errorf("camelSchema.Lookup(rootNode.id) = (%v, %v), want root_node.id", f, ok)
	}
	plan, err := camelSchema.ResolveRead(fields.MustParse("createTime,wrappedScore"))
	if err != nil {
		t.Fatalf("camelSchema.ResolveRead() error = %v", err)
	}
	var gotPaths []string
	for p := range plan.Paths() {
		gotPaths = append(gotPaths, p.String())
	}
	if diff := cmp.Diff([]string{"create_time", "wrapped_score"}, gotPaths); diff != "" {
		t.Errorf("camelSchema.ResolveRead() paths mismatch (-want +got):\n%s", diff)
	}

	if _, err := FieldSchema(nil); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("FieldSchema(nil) = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := FieldSchema(emptyMD); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("FieldSchema(empty) = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := FieldSchema(resMD, FieldSchemaOptions{MaxDepth: -1}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("FieldSchema(depth=-1) = %v, want ErrInvalidOption", err)
	}
}

func TestFilterSchema(t *testing.T) {
	fd := buildSchemaTestFile(t)
	resMD := fd.Messages().ByName("Resource")
	emptyMD := fd.Messages().ByName("EmptyMsg")

	fs := MustFilterSchema(resMD, FilterSchemaOptions{
		Schema: filtering.SchemaOptions{UndefinedMapKeys: true},
	})

	validFilters := []string{
		`title = "Dune" AND state = ACTIVE`,
		`create_time > "2025-01-01T00:00:00Z" AND ttl <= 30s`,
		`labels.env = 42 AND tags:"sci-fi"`,
		`extra.author = "Frank" AND wrapped_score >= 4.5 AND opt_count = 10`,
		`root_node.id = "n1"`,
	}
	for _, expr := range validFilters {
		if _, err := fs.Parse(expr); err != nil {
			t.Errorf("fs.Parse(%q) error = %v", expr, err)
		}
	}

	if _, err := fs.Parse(`state = UNKNOWN_VALUE`); err == nil {
		t.Errorf("expected error for unknown enum value")
	}

	shallow := MustFilterSchema(resMD, FilterSchemaOptions{MaxDepth: 1})
	if _, err := shallow.Parse(`root_node.id = "n1"`); err == nil {
		t.Errorf("FilterSchemaOptions{MaxDepth: 1} should not allow nested traversal root_node.id")
	}
	if _, err := FilterSchema(resMD, FilterSchemaOptions{MaxDepth: 0}); err != nil {
		t.Errorf("FilterSchema(depth=0) error = %v, want nil (default depth)", err)
	}

	if _, err := FilterSchema(nil); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("FilterSchema(nil) = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := FilterSchema(emptyMD); !errors.Is(err, ErrInvalidDescriptor) {
		t.Errorf("FilterSchema(empty) = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := FilterSchema(resMD, FilterSchemaOptions{MaxDepth: -1}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("FilterSchema(depth=-1) = %v, want ErrInvalidOption", err)
	}
}

func buildOrderSchemaTestFile(tb testing.TB) protoreflect.FileDescriptor {
	tb.Helper()
	fdp := &descriptorpb.FileDescriptorProto{
		Name:    new("test/order_schema.proto"),
		Package: new("order.v1"),
		Syntax:  new("proto3"),
		Dependency: []string{
			"google/protobuf/timestamp.proto",
			"google/protobuf/duration.proto",
			"google/protobuf/struct.proto",
			"google/protobuf/any.proto",
			"google/protobuf/empty.proto",
			"google/protobuf/field_mask.proto",
			"google/protobuf/wrappers.proto",
		},
		EnumType: []*descriptorpb.EnumDescriptorProto{
			{
				Name: new("Priority"),
				Value: []*descriptorpb.EnumValueDescriptorProto{
					{Name: new("PRIORITY_UNSPECIFIED"), Number: proto.Int32(0)},
					{Name: new("LOW"), Number: proto.Int32(1)},
					{Name: new("HIGH"), Number: proto.Int32(2)},
				},
			},
		},
		MessageType: []*descriptorpb.DescriptorProto{
			{Name: new("EmptyMsg")},
			{
				Name: new("UnsortableOnly"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{Name: new("tags"), Number: proto.Int32(1), Label: descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), JsonName: new("tags")},
					{Name: new("payload"), Number: proto.Int32(2), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.Any"), JsonName: new("payload")},
					{Name: new("meta"), Number: proto.Int32(3), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.Struct"), JsonName: new("meta")},
					{Name: new("mask"), Number: proto.Int32(4), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.FieldMask"), JsonName: new("mask")},
					{Name: new("nothing"), Number: proto.Int32(5), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.Empty"), JsonName: new("nothing")},
				},
			},
			{
				Name: new("Child"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{Name: new("label"), Number: proto.Int32(1), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), JsonName: new("label")},
					{Name: new("rank"), Number: proto.Int32(2), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum(), JsonName: new("rank")},
				},
			},
			{
				Name: new("Node"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{Name: new("id"), Number: proto.Int32(1), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), JsonName: new("id")},
					{Name: new("next"), Number: proto.Int32(2), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".order.v1.Node"), JsonName: new("next")},
				},
			},
			{
				Name: new("AllTypes"),
				NestedType: []*descriptorpb.DescriptorProto{
					{
						Name:    new("LabelsEntry"),
						Options: &descriptorpb.MessageOptions{MapEntry: new(true)},
						Field: []*descriptorpb.FieldDescriptorProto{
							{Name: new("key"), Number: proto.Int32(1), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), JsonName: new("key")},
							{Name: new("value"), Number: proto.Int32(2), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), JsonName: new("value")},
						},
					},
				},
				Field: []*descriptorpb.FieldDescriptorProto{
					{Name: new("str"), Number: proto.Int32(1), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), JsonName: new("str")},
					{Name: new("raw"), Number: proto.Int32(2), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_BYTES.Enum(), JsonName: new("raw")},
					{Name: new("i32"), Number: proto.Int32(3), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum(), JsonName: new("i32")},
					{Name: new("i64"), Number: proto.Int32(4), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_SINT64.Enum(), JsonName: new("i64")},
					{Name: new("u32"), Number: proto.Int32(5), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_UINT32.Enum(), JsonName: new("u32")},
					{Name: new("u64"), Number: proto.Int32(6), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_FIXED64.Enum(), JsonName: new("u64")},
					{Name: new("f32"), Number: proto.Int32(7), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_FLOAT.Enum(), JsonName: new("f32")},
					{Name: new("f64"), Number: proto.Int32(8), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_DOUBLE.Enum(), JsonName: new("f64")},
					{Name: new("flag"), Number: proto.Int32(9), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_BOOL.Enum(), JsonName: new("flag")},
					{Name: new("priority"), Number: proto.Int32(10), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_ENUM.Enum(), TypeName: new(".order.v1.Priority"), JsonName: new("priority")},
					{Name: new("create_time"), Number: proto.Int32(11), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.Timestamp"), JsonName: new("createTime")},
					{Name: new("ttl"), Number: proto.Int32(12), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.Duration"), JsonName: new("ttl")},
					{Name: new("w_str"), Number: proto.Int32(13), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.StringValue"), JsonName: new("wStr")},
					{Name: new("w_bytes"), Number: proto.Int32(14), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.BytesValue"), JsonName: new("wBytes")},
					{Name: new("w_int"), Number: proto.Int32(15), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.Int64Value"), JsonName: new("wInt")},
					{Name: new("w_uint"), Number: proto.Int32(16), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.UInt32Value"), JsonName: new("wUint")},
					{Name: new("w_float"), Number: proto.Int32(17), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.DoubleValue"), JsonName: new("wFloat")},
					{Name: new("w_bool"), Number: proto.Int32(18), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.BoolValue"), JsonName: new("wBool")},
					{Name: new("tags"), Number: proto.Int32(19), Label: descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), JsonName: new("tags")},
					{Name: new("labels"), Number: proto.Int32(20), Label: descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".order.v1.AllTypes.LabelsEntry"), JsonName: new("labels")},
					{Name: new("any_val"), Number: proto.Int32(21), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.Any"), JsonName: new("anyVal")},
					{Name: new("struct_val"), Number: proto.Int32(22), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".google.protobuf.Struct"), JsonName: new("structVal")},
					{Name: new("primary_child"), Number: proto.Int32(23), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".order.v1.Child"), JsonName: new("primaryChild")},
					{Name: new("secondary_child"), Number: proto.Int32(24), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".order.v1.Child"), JsonName: new("secondaryChild")},
					{Name: new("root_node"), Number: proto.Int32(25), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: new(".order.v1.Node"), JsonName: new("rootNode")},
				},
			},
		},
	}
	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		tb.Fatalf("NewFile(order_schema) error = %v", err)
	}
	return fd
}

func TestOrderSchema(t *testing.T) {
	fd := buildOrderSchemaTestFile(t)
	allMD := fd.Messages().ByName("AllTypes")
	nodeMD := fd.Messages().ByName("Node")
	emptyMD := fd.Messages().ByName("EmptyMsg")
	unsortableMD := fd.Messages().ByName("UnsortableOnly")

	t.Run("auto_discovery_types_dag_and_cycle_guard", func(t *testing.T) {
		nulls := map[string]ordering.NullsOrder{
			"create_time":        ordering.NullsLast,
			"primary_child.rank": ordering.NullsFirst,
		}
		schema := MustOrderSchema(allMD, OrderSchemaOptions{
			DefaultOrder:     "create_time desc",
			TieBreaker:       "str",
			CamelCaseAliases: true,
			AllowCrossParent: true,
			Nulls:            nulls,
		})
		nulls["str"] = ordering.NullsFirst

		wantTypes := map[string]ordering.ValueType{
			"str":                   ordering.TypeString,
			"raw":                   ordering.TypeBytes,
			"i32":                   ordering.TypeInt64,
			"i64":                   ordering.TypeInt64,
			"u32":                   ordering.TypeUint64,
			"u64":                   ordering.TypeUint64,
			"f32":                   ordering.TypeFloat64,
			"f64":                   ordering.TypeFloat64,
			"flag":                  ordering.TypeBool,
			"priority":              ordering.TypeEnum,
			"create_time":           ordering.TypeTimestamp,
			"ttl":                   ordering.TypeDuration,
			"w_str":                 ordering.TypeString,
			"w_bytes":               ordering.TypeBytes,
			"w_int":                 ordering.TypeInt64,
			"w_uint":                ordering.TypeUint64,
			"w_float":               ordering.TypeFloat64,
			"w_bool":                ordering.TypeBool,
			"primary_child.label":   ordering.TypeString,
			"primary_child.rank":    ordering.TypeInt64,
			"secondary_child.label": ordering.TypeString,
			"secondary_child.rank":  ordering.TypeInt64,
			"root_node.id":          ordering.TypeString,
		}
		for path, wantType := range wantTypes {
			f, ok := schema.Lookup(path)
			if !ok {
				t.Fatalf("Lookup(%q) not found", path)
			}
			if f.Type() != wantType {
				t.Errorf("%s type = %v, want %v", path, f.Type(), wantType)
			}
		}

		for _, skipped := range []string{"tags", "labels", "any_val", "struct_val", "primary_child", "root_node", "root_node.next.id"} {
			if _, ok := schema.Lookup(skipped); ok {
				t.Errorf("Lookup(%q) unexpectedly present", skipped)
			}
		}

		prioField, _ := schema.Lookup("priority")
		if diff := cmp.Diff([]string{"PRIORITY_UNSPECIFIED", "LOW", "HIGH"}, slices.Collect(prioField.EnumValues())); diff != "" {
			t.Errorf("priority enum values mismatch (-want +got):\n%s", diff)
		}

		ctField, _ := schema.Lookup("create_time")
		if ctField.Nulls() != ordering.NullsLast {
			t.Errorf("create_time nulls = %v, want LAST", ctField.Nulls())
		}
		rankField, _ := schema.Lookup("primary_child.rank")
		if rankField.Nulls() != ordering.NullsFirst {
			t.Errorf("primary_child.rank nulls = %v, want FIRST", rankField.Nulls())
		}
		strField, _ := schema.Lookup("str")
		if strField.Nulls() != ordering.NullsDefault {
			t.Errorf("caller map mutation leaked into str nulls = %v", strField.Nulls())
		}

		plan, err := schema.Parse("createTime desc", ordering.ResolveOptions{WildcardParent: true})
		if err != nil {
			t.Fatalf("schema.Parse(camelCase + wildcardParent) error = %v", err)
		}
		if plan.String() != "create_time desc, str" {
			t.Errorf("plan.String() = %q, want %q", plan.String(), "create_time desc, str")
		}
	})

	t.Run("explicit_fields_max_depth_and_disable_traversal", func(t *testing.T) {
		explicit := MustOrderSchema(allMD, OrderSchemaOptions{
			Fields: []string{"create_time", "root_node.next.id", "priority"},
			Nulls:  map[string]ordering.NullsOrder{"create_time": ordering.NullsLast},
		})
		if got := len(slices.Collect(explicit.Fields())); got != 3 {
			t.Fatalf("len(Fields) = %d, want 3", got)
		}
		if _, ok := explicit.Lookup("root_node.next.id"); !ok {
			t.Errorf("explicit cyclic finite path root_node.next.id not found")
		}
		if _, ok := explicit.Lookup("str"); ok {
			t.Errorf("unlisted field str should not be present")
		}

		shallow := MustOrderSchema(allMD, OrderSchemaOptions{MaxDepth: 1})
		if _, ok := shallow.Lookup("primary_child.label"); ok {
			t.Errorf("MaxDepth=1 should not discover nested primary_child.label")
		}
		if _, ok := shallow.Lookup("str"); !ok {
			t.Errorf("MaxDepth=1 should discover top-level str")
		}

		noTrav := MustOrderSchema(allMD, OrderSchemaOptions{DisableTraversal: true})
		if _, ok := noTrav.Lookup("primary_child.label"); ok {
			t.Errorf("DisableTraversal auto-discovery should skip nested fields")
		}
		if _, ok := noTrav.Lookup("str"); !ok {
			t.Errorf("DisableTraversal auto-discovery should keep top-level fields")
		}

		nodeAuto := MustOrderSchema(nodeMD)
		if got := len(slices.Collect(nodeAuto.Fields())); got != 1 {
			t.Errorf("Node auto-discovery len(Fields) = %d, want 1 (id)", got)
		}
	})

	t.Run("errors", func(t *testing.T) {
		cases := []struct {
			name    string
			md      protoreflect.MessageDescriptor
			opts    []OrderSchemaOptions
			wantErr error
		}{
			{name: "nil_descriptor", md: nil, wantErr: ErrInvalidDescriptor},
			{name: "empty_message", md: emptyMD, wantErr: ErrInvalidDescriptor},
			{name: "unsortable_only_message", md: unsortableMD, wantErr: ErrInvalidDescriptor},
			{name: "negative_max_depth", md: allMD, opts: []OrderSchemaOptions{{MaxDepth: -1}}, wantErr: ErrInvalidOption},
			{name: "explicit_empty_path", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{""}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_leading_dot", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{".str"}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_double_dot", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"primary_child..label"}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_unknown_field", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"missing"}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_traverse_scalar", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"str.sub"}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_traverse_wkt", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"create_time.seconds"}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_repeated_field", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"tags"}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_map_field", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"labels"}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_any_field", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"any_val"}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_struct_field", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"struct_val"}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_non_leaf_message", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"primary_child"}}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_exceeds_max_depth", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"primary_child.label"}, MaxDepth: 1}}, wantErr: ErrInvalidDescriptor},
			{name: "explicit_dotted_with_disable_traversal", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"primary_child.label"}, DisableTraversal: true}}, wantErr: ordering.ErrInvalidSchema},
			{name: "nulls_unknown_key", md: allMD, opts: []OrderSchemaOptions{{Nulls: map[string]ordering.NullsOrder{"missing": ordering.NullsLast}}}, wantErr: ErrInvalidOption},
			{name: "nulls_unsortable_key", md: allMD, opts: []OrderSchemaOptions{{Nulls: map[string]ordering.NullsOrder{"tags": ordering.NullsLast}}}, wantErr: ErrInvalidOption},
			{name: "nulls_excluded_by_explicit_fields", md: allMD, opts: []OrderSchemaOptions{{Fields: []string{"str"}, Nulls: map[string]ordering.NullsOrder{"create_time": ordering.NullsLast}}}, wantErr: ErrInvalidOption},
			{name: "nulls_invalid_order_value", md: allMD, opts: []OrderSchemaOptions{{Nulls: map[string]ordering.NullsOrder{"str": ordering.NullsOrder(99)}}}, wantErr: ErrInvalidOption},
			{name: "invalid_default_order", md: allMD, opts: []OrderSchemaOptions{{DefaultOrder: "missing desc"}}, wantErr: ordering.ErrInvalidSchema},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := OrderSchema(tc.md, tc.opts...); !errors.Is(err, tc.wantErr) {
					t.Fatalf("OrderSchema() error = %v, want %v", err, tc.wantErr)
				}
			})
		}

		defer func() {
			if r := recover(); r == nil {
				t.Errorf("MustOrderSchema(nil) did not panic")
			}
		}()
		_ = MustOrderSchema(nil)
	})
}

func BenchmarkOrderSchema(b *testing.B) {
	fd := buildOrderSchemaTestFile(b)
	allMD := fd.Messages().ByName("AllTypes")
	opts := OrderSchemaOptions{
		DefaultOrder:     "create_time desc",
		TieBreaker:       "str",
		CamelCaseAliases: true,
		Nulls:            map[string]ordering.NullsOrder{"create_time": ordering.NullsLast},
	}
	b.ReportAllocs()
	for b.Loop() {
		s, err := OrderSchema(allMD, opts)
		if err != nil || s == nil {
			b.Fatalf("OrderSchema() = (%v, %v)", s, err)
		}
	}
}
