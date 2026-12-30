package aipproto

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
)

func buildBehaviorTestFile(tb testing.TB) protoreflect.FileDescriptor {
	tb.Helper()

	fiOpts := func(format annotations.FieldInfo_Format, refTypes ...string) *descriptorpb.FieldOptions {
		fi := &annotations.FieldInfo{Format: format}
		for _, rt := range refTypes {
			fi.ReferencedTypes = append(fi.ReferencedTypes, &annotations.TypeReference{TypeName: rt})
		}
		o := &descriptorpb.FieldOptions{}
		proto.SetExtension(o, annotations.E_FieldInfo, fi)
		return o
	}

	fbOpts := func(bs ...annotations.FieldBehavior) *descriptorpb.FieldOptions {
		o := &descriptorpb.FieldOptions{}
		proto.SetExtension(o, annotations.E_FieldBehavior, bs)
		return o
	}

	fbWithRefOpts := func(refType string, bs ...annotations.FieldBehavior) *descriptorpb.FieldOptions {
		o := &descriptorpb.FieldOptions{}
		proto.SetExtension(o, annotations.E_FieldBehavior, bs)
		proto.SetExtension(o, annotations.E_ResourceReference, &annotations.ResourceReference{Type: refType})
		return o
	}

	customResOpts := &descriptorpb.MessageOptions{}
	proto.SetExtension(customResOpts, annotations.E_Resource, &annotations.ResourceDescriptor{
		Type:      "net.example.com/CustomResource",
		Pattern:   []string{"customs/{custom}"},
		NameField: "resource_name",
		Singular:  "custom",
		Plural:    "customs",
	})

	fdp := &descriptorpb.FileDescriptorProto{
		Name:    new("test/behavior.proto"),
		Package: new("net.v1"),
		Syntax:  new("proto3"),
		Dependency: []string{
			"google/api/field_behavior.proto",
			"google/api/field_info.proto",
			"google/api/resource.proto",
			"google/protobuf/any.proto",
		},
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: new("Target"),
				NestedType: []*descriptorpb.DescriptorProto{
					{
						Name: new("Inner"),
						Field: []*descriptorpb.FieldDescriptorProto{
							{
								Name:     new("label"),
								Number:   proto.Int32(1),
								Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
								Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
								JsonName: new("label"),
							},
						},
					},
				},
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("id"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("id"),
					},
					{
						Name:     new("name"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("name"),
						Options:  fbOpts(annotations.FieldBehavior_IDENTIFIER),
					},
				},
			},
			{
				Name:    new("CustomNamedResource"),
				Options: customResOpts,
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("resource_name"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("resourceName"),
						Options:  fbOpts(annotations.FieldBehavior_IDENTIFIER),
					},
					{
						Name:     new("name"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("name"),
						Options:  fbOpts(annotations.FieldBehavior_IDENTIFIER),
					},
				},
			},
			{
				Name: new("Endpoint"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("ipv6"),
						Number:   proto.Int32(5),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("ipv6"),
						Options:  fiOpts(annotations.FieldInfo_IPV6),
					},
					{
						Name:     new("ipv4"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("ipv4"),
						Options:  fiOpts(annotations.FieldInfo_IPV4),
					},
					{
						Name:     new("server_id"),
						Number:   proto.Int32(3),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("serverId"),
						Options:  fbOpts(annotations.FieldBehavior_OUTPUT_ONLY),
					},
					{
						Name:     new("secret"),
						Number:   proto.Int32(4),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("secret"),
						Options:  fbOpts(annotations.FieldBehavior_INPUT_ONLY),
					},
				},
			},
			{
				Name: new("Request"),
				OneofDecl: []*descriptorpb.OneofDescriptorProto{
					{Name: new("_optional_uuid")},
				},
				NestedType: []*descriptorpb.DescriptorProto{
					{
						Name:    new("NamedEndpointsEntry"),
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
								Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
								TypeName: new(".net.v1.Endpoint"),
								JsonName: new("value"),
							},
						},
					},
				},
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("any_ip"),
						Number:   proto.Int32(6),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("anyIp"),
						Options:  fiOpts(annotations.FieldInfo_IPV4_OR_IPV6),
					},
					{
						Name:     new("request_id"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("requestId"),
						Options:  fiOpts(annotations.FieldInfo_UUID4),
					},
					{
						Name:     new("extra_ids"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("extraIds"),
						Options:  fiOpts(annotations.FieldInfo_UUID4),
					},
					{
						Name:     new("primary"),
						Number:   proto.Int32(3),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".net.v1.Endpoint"),
						JsonName: new("primary"),
					},
					{
						Name:     new("backups"),
						Number:   proto.Int32(4),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".net.v1.Endpoint"),
						JsonName: new("backups"),
					},
					{
						Name:     new("named_endpoints"),
						Number:   proto.Int32(5),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".net.v1.Request.NamedEndpointsEntry"),
						JsonName: new("namedEndpoints"),
					},
					{
						Name:     new("payload"),
						Number:   proto.Int32(7),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".google.protobuf.Any"),
						JsonName: new("payload"),
						Options:  fiOpts(annotations.FieldInfo_FORMAT_UNSPECIFIED, "Target", "Target.Inner", "google.protobuf.Empty"),
					},
					{
						Name:     new("wild_payload"),
						Number:   proto.Int32(8),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".google.protobuf.Any"),
						JsonName: new("wildPayload"),
						Options:  fiOpts(annotations.FieldInfo_FORMAT_UNSPECIFIED, "*"),
					},
					{
						Name:     new("next"),
						Number:   proto.Int32(9),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".net.v1.Request"),
						JsonName: new("next"),
					},
					{
						Name:     new("non_empty_default_field"),
						Number:   proto.Int32(10),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("nonEmptyDefaultField"),
						Options:  fbOpts(annotations.FieldBehavior_OPTIONAL, annotations.FieldBehavior_NON_EMPTY_DEFAULT),
					},
					{
						Name:           new("optional_uuid"),
						Number:         proto.Int32(11),
						Label:          descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:           descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						OneofIndex:     proto.Int32(0),
						Proto3Optional: new(true),
						JsonName:       new("optionalUuid"),
						Options:        fiOpts(annotations.FieldInfo_UUID4),
					},
				},
			},
			{
				Name: new("BadAnnotations"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("unspec_fb"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("unspecFb"),
						Options:  fbOpts(annotations.FieldBehavior_FIELD_BEHAVIOR_UNSPECIFIED),
					},
					{
						Name:     new("conflict_fb"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("conflictFb"),
						Options:  fbOpts(annotations.FieldBehavior_REQUIRED, annotations.FieldBehavior_OUTPUT_ONLY),
					},
					{
						Name:     new("bad_unordered"),
						Number:   proto.Int32(3),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("badUnordered"),
						Options:  fbOpts(annotations.FieldBehavior_UNORDERED_LIST),
					},
					{
						Name:     new("bad_uuid_int"),
						Number:   proto.Int32(4),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum(),
						JsonName: new("badUuidInt"),
						Options:  fiOpts(annotations.FieldInfo_UUID4),
					},
					{
						Name:     new("bad_reftype_str"),
						Number:   proto.Int32(5),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("badReftypeStr"),
						Options:  fiOpts(annotations.FieldInfo_FORMAT_UNSPECIFIED, "Target"),
					},
					{
						Name:     new("non_name_ident"),
						Number:   proto.Int32(6),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("nonNameIdent"),
						Options:  fbOpts(annotations.FieldBehavior_IDENTIFIER),
					},
					{
						Name:     new("name"),
						Number:   proto.Int32(7),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("name"),
						Options:  fbWithRefOpts("net.example.com/Target", annotations.FieldBehavior_IDENTIFIER),
					},
				},
			},
		},
	}

	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		tb.Fatalf("NewFile(behavior) error = %v", err)
	}
	return fd
}

func TestFieldFormatEnumAndExtractors(t *testing.T) {
	if FormatUnspecified.Valid() || FieldFormat(99).Valid() {
		t.Errorf("unexpected Valid() for unspecified/out-of-range")
	}
	for _, f := range []FieldFormat{FormatUUID4, FormatIPv4, FormatIPv6, FormatIPv4OrIPv6} {
		if !f.Valid() || f.String() == "" {
			t.Errorf("format %v invalid", f)
		}
	}
	if FormatUnspecified.String() != "FORMAT_UNSPECIFIED" || FieldFormat(99).String() != "FIELD_FORMAT(99)" {
		t.Errorf("unexpected String() output")
	}

	fd := buildBehaviorTestFile(t)
	reqMD := fd.Messages().ByName("Request")
	badMD := fd.Messages().ByName("BadAnnotations")
	targetMD := fd.Messages().ByName("Target")
	customMD := fd.Messages().ByName("CustomNamedResource")

	b, err := ExtractFieldBehavior(reqMD.Fields().ByName("non_empty_default_field"))
	if err != nil || b != fields.BehaviorOptional {
		t.Fatalf("ExtractFieldBehavior(non_empty_default) = (%v, %v), want (OPTIONAL, nil)", b, err)
	}
	if b, err := ExtractFieldBehavior(targetMD.Fields().ByName("name")); err != nil || b != fields.BehaviorIdentifier {
		t.Fatalf("ExtractFieldBehavior(Target.name) = (%v, %v), want (IDENTIFIER, nil)", b, err)
	}
	if b, err := ExtractFieldBehavior(customMD.Fields().ByName("resource_name")); err != nil || b != fields.BehaviorIdentifier {
		t.Fatalf("ExtractFieldBehavior(CustomNamedResource.resource_name) = (%v, %v), want (IDENTIFIER, nil)", b, err)
	}
	if _, err := ExtractFieldBehavior(customMD.Fields().ByName("name")); !errors.Is(err, ErrInvalidFieldBehavior) {
		t.Errorf("ExtractFieldBehavior(CustomNamedResource.name) = %v, want ErrInvalidFieldBehavior", err)
	}
	for _, name := range []string{"unspec_fb", "conflict_fb", "bad_unordered", "non_name_ident", "name"} {
		if _, err := ExtractFieldBehavior(badMD.Fields().ByName(protoreflect.Name(name))); !errors.Is(err, ErrInvalidFieldBehavior) {
			t.Errorf("ExtractFieldBehavior(%s) = %v, want ErrInvalidFieldBehavior", name, err)
		}
	}
	if _, err := ExtractFieldBehavior(nil); !errors.Is(err, ErrInvalidFieldBehavior) {
		t.Errorf("ExtractFieldBehavior(nil) = %v, want ErrInvalidFieldBehavior", err)
	}

	fi, ok, err := ExtractFieldInfo(reqMD.Fields().ByName("payload"))
	if err != nil || !ok || fi.Format != FormatUnspecified || len(fi.ReferencedTypes) != 3 {
		t.Fatalf("ExtractFieldInfo(payload) = (%+v, %v, %v)", fi, ok, err)
	}
	for _, name := range []string{"bad_uuid_int", "bad_reftype_str"} {
		if _, _, err := ExtractFieldInfo(badMD.Fields().ByName(protoreflect.Name(name))); !errors.Is(err, ErrInvalidFieldInfo) {
			t.Errorf("ExtractFieldInfo(%s) = %v, want ErrInvalidFieldInfo", name, err)
		}
	}
	if _, _, err := ExtractFieldInfo(nil); !errors.Is(err, ErrInvalidFieldInfo) {
		t.Errorf("ExtractFieldInfo(nil) = %v, want ErrInvalidFieldInfo", err)
	}
}

func TestClearOutputOnlyAndInputOnly(t *testing.T) {
	fd := buildBehaviorTestFile(t)
	reqMD := fd.Messages().ByName("Request")
	epMD := fd.Messages().ByName("Endpoint")

	makeEndpoint := func() *dynamicpb.Message {
		ep := dynamicpb.NewMessage(epMD)
		setStr(ep, "ipv4", "1.2.3.4")
		setStr(ep, "server_id", "srv-1")
		setStr(ep, "secret", "pw-1")
		return ep
	}

	req := dynamicpb.NewMessage(reqMD)
	req.Set(reqMD.Fields().ByName("primary"), protoreflect.ValueOfMessage(makeEndpoint()))
	req.Mutable(reqMD.Fields().ByName("backups")).List().Append(protoreflect.ValueOfMessage(makeEndpoint()))
	req.Mutable(reqMD.Fields().ByName("named_endpoints")).Map().Set(protoreflect.ValueOfString("a").MapKey(), protoreflect.ValueOfMessage(makeEndpoint()))

	if err := ClearOutputOnly(req); err != nil {
		t.Fatalf("ClearOutputOnly() error = %v", err)
	}
	checkEndpoints := func(wantServerID, wantSecret string) {
		t.Helper()
		p := req.Get(reqMD.Fields().ByName("primary")).Message().(*dynamicpb.Message)
		b0 := req.Get(reqMD.Fields().ByName("backups")).List().Get(0).Message().(*dynamicpb.Message)
		mA := req.Get(reqMD.Fields().ByName("named_endpoints")).Map().Get(protoreflect.ValueOfString("a").MapKey()).Message().(*dynamicpb.Message)
		for _, ep := range []*dynamicpb.Message{p, b0, mA} {
			if getStr(ep, "server_id") != wantServerID || getStr(ep, "secret") != wantSecret || getStr(ep, "ipv4") != "1.2.3.4" {
				t.Errorf("endpoint = (server_id=%q, secret=%q, ipv4=%q), want (%q, %q, 1.2.3.4)", getStr(ep, "server_id"), getStr(ep, "secret"), getStr(ep, "ipv4"), wantServerID, wantSecret)
			}
		}
	}
	checkEndpoints("", "pw-1")

	if err := ClearInputOnly(req); err != nil {
		t.Fatalf("ClearInputOnly() error = %v", err)
	}
	checkEndpoints("", "")

	if err := ClearOutputOnly(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ClearOutputOnly(nil) = %v, want ErrInvalidOption", err)
	}
	if err := ClearInputOnly(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ClearInputOnly(nil) = %v, want ErrInvalidOption", err)
	}
}

func TestValidateAndNormalizeFieldFormats(t *testing.T) {
	fd := buildBehaviorTestFile(t)
	reqMD := fd.Messages().ByName("Request")
	epMD := fd.Messages().ByName("Endpoint")
	targetMD := fd.Messages().ByName("Target")

	t.Run("normalize_valid_values_across_nested_repeated_and_map", func(t *testing.T) {
		req := dynamicpb.NewMessage(reqMD)
		setStr(req, "request_id", "F47AC10B-58CC-4372-A567-0E02B2C3D479")
		setStr(req, "any_ip", "001.022.233.040")
		req.Mutable(reqMD.Fields().ByName("extra_ids")).List().Append(protoreflect.ValueOfString("550E8400-E29B-41D4-A716-446655440000"))

		ep := dynamicpb.NewMessage(epMD)
		setStr(ep, "ipv4", "010.000.000.001")
		setStr(ep, "ipv6", "2001:0DB8:0000:0000:0000:0000:0000:0001")
		req.Set(reqMD.Fields().ByName("primary"), protoreflect.ValueOfMessage(ep))

		epMap := dynamicpb.NewMessage(epMD)
		setStr(epMap, "ipv6", "2001:0DB8:0::0")
		req.Mutable(reqMD.Fields().ByName("named_endpoints")).Map().Set(protoreflect.ValueOfString("edge").MapKey(), protoreflect.ValueOfMessage(epMap))

		targetAny, err := anypb.New(dynamicpb.NewMessage(targetMD))
		if err != nil {
			t.Fatalf("anypb.New(Target) error = %v", err)
		}
		req.Set(reqMD.Fields().ByName("payload"), protoreflect.ValueOfMessage(targetAny.ProtoReflect()))

		wildAny, err := anypb.New(wrapperspb.String("anything"))
		if err != nil {
			t.Fatalf("anypb.New(StringValue) error = %v", err)
		}
		req.Set(reqMD.Fields().ByName("wild_payload"), protoreflect.ValueOfMessage(wildAny.ProtoReflect()))

		if err := ValidateFieldFormats(req); err != nil {
			t.Fatalf("ValidateFieldFormats() error = %v", err)
		}
		if err := NormalizeFieldFormats(req); err != nil {
			t.Fatalf("NormalizeFieldFormats() error = %v", err)
		}

		if got := getStr(req, "request_id"); got != "f47ac10b-58cc-4372-a567-0e02b2c3d479" {
			t.Errorf("request_id = %q", got)
		}
		if got := getStr(req, "any_ip"); got != "1.22.233.40" {
			t.Errorf("any_ip = %q", got)
		}
		if got := req.Get(reqMD.Fields().ByName("extra_ids")).List().Get(0).String(); got != "550e8400-e29b-41d4-a716-446655440000" {
			t.Errorf("extra_ids[0] = %q", got)
		}
		p := req.Get(reqMD.Fields().ByName("primary")).Message().(*dynamicpb.Message)
		if getStr(p, "ipv4") != "10.0.0.1" || getStr(p, "ipv6") != "2001:db8::1" {
			t.Errorf("primary = (%q, %q)", getStr(p, "ipv4"), getStr(p, "ipv6"))
		}
		mEdge := req.Get(reqMD.Fields().ByName("named_endpoints")).Map().Get(protoreflect.ValueOfString("edge").MapKey()).Message().(*dynamicpb.Message)
		if getStr(mEdge, "ipv6") != "2001:db8::" {
			t.Errorf("named_endpoints[edge].ipv6 = %q, want 2001:db8::", getStr(mEdge, "ipv6"))
		}
	})

	t.Run("skips_empty_singular_rejects_empty_repeated_and_atomic_on_error", func(t *testing.T) {
		req := dynamicpb.NewMessage(reqMD)
		setStr(req, "request_id", "")
		setStr(req, "any_ip", "bad-ip")
		req.Mutable(reqMD.Fields().ByName("extra_ids")).List().Append(protoreflect.ValueOfString("F47AC10B-58CC-4372-A567-0E02B2C3D479"))
		req.Mutable(reqMD.Fields().ByName("extra_ids")).List().Append(protoreflect.ValueOfString(""))

		ep := dynamicpb.NewMessage(epMD)
		setStr(ep, "ipv6", "not-v6")
		setStr(ep, "ipv4", "not-v4")
		req.Set(reqMD.Fields().ByName("primary"), protoreflect.ValueOfMessage(ep))

		badAny, err := anypb.New(wrapperspb.String("disallowed"))
		if err != nil {
			t.Fatalf("anypb.New() error = %v", err)
		}
		req.Set(reqMD.Fields().ByName("payload"), protoreflect.ValueOfMessage(badAny.ProtoReflect()))

		err = NormalizeFieldFormats(req, FieldInfoOptions{ErrorDomain: "net.example.com"})
		if err == nil {
			t.Fatalf("expected validation error")
		}
		if !errors.Is(err, ErrInvalidFieldFormat) || !errors.Is(err, ErrInvalidReferencedType) {
			t.Fatalf("error = %v, want both ErrInvalidFieldFormat and ErrInvalidReferencedType", err)
		}
		if aipstatus.CodeOf(err) != aipstatus.CodeInvalidArgument {
			t.Errorf("code = %v, want INVALID_ARGUMENT", aipstatus.CodeOf(err))
		}
		info, ok := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
		if !ok || info.Domain != "net.example.com" {
			t.Errorf("ErrorInfo = (%+v, %v)", info, ok)
		}
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
		if !ok {
			t.Fatalf("missing BadRequest detail")
		}
		gotFields := make([]string, len(br.FieldViolations))
		for i, fv := range br.FieldViolations {
			gotFields[i] = fv.Field
		}
		wantFields := []string{
			"extra_ids[1]",
			"primary.ipv4",
			"primary.ipv6",
			"any_ip",
			"payload",
		}
		if diff := cmp.Diff(wantFields, gotFields); diff != "" {
			t.Errorf("violation field order mismatch (-want +got):\n%s", diff)
		}
		if got := req.Get(reqMD.Fields().ByName("extra_ids")).List().Get(0).String(); got != "F47AC10B-58CC-4372-A567-0E02B2C3D479" {
			t.Errorf("NormalizeFieldFormats mutated message despite errors: extra_ids[0] = %q", got)
		}
	})

	t.Run("explicit_optional_empty_string_and_nested_relative_ref_type", func(t *testing.T) {
		req := dynamicpb.NewMessage(reqMD)
		if err := ValidateFieldFormats(req); err != nil {
			t.Fatalf("ValidateFieldFormats(unset optional_uuid) error = %v", err)
		}

		innerMD := targetMD.Messages().ByName("Inner")
		innerAny, err := anypb.New(dynamicpb.NewMessage(innerMD))
		if err != nil {
			t.Fatalf("anypb.New(Target.Inner) error = %v", err)
		}
		req.Set(reqMD.Fields().ByName("payload"), protoreflect.ValueOfMessage(innerAny.ProtoReflect()))
		if err := ValidateFieldFormats(req); err != nil {
			t.Fatalf("ValidateFieldFormats(Target.Inner relative ref) error = %v", err)
		}

		setStr(req, "optional_uuid", "")
		err = ValidateFieldFormats(req)
		if !errors.Is(err, ErrInvalidFieldFormat) {
			t.Fatalf("ValidateFieldFormats(explicit empty optional_uuid) = %v, want ErrInvalidFieldFormat", err)
		}
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
		if !ok || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != "optional_uuid" {
			t.Errorf("BadRequest violations = %+v, want [optional_uuid]", br.FieldViolations)
		}
	})

	t.Run("options_and_cycle_protection", func(t *testing.T) {
		req := dynamicpb.NewMessage(reqMD)
		setStr(req, "request_id", "F47AC10B-58CC-4372-A567-0E02B2C3D479")
		setStr(req, "any_ip", "001.022.233.040")
		badAny, _ := anypb.New(wrapperspb.String("disallowed"))
		req.Set(reqMD.Fields().ByName("payload"), protoreflect.ValueOfMessage(badAny.ProtoReflect()))

		if err := ValidateFieldFormats(req, FieldInfoOptions{CaseSensitive: true, SkipReferencedTypesCheck: true}); !errors.Is(err, ErrInvalidFieldFormat) {
			t.Errorf("CaseSensitive = %v, want ErrInvalidFieldFormat", err)
		}
		if err := ValidateFieldFormats(req, FieldInfoOptions{DisallowIPv4LeadingZeros: true, SkipReferencedTypesCheck: true}); !errors.Is(err, ErrInvalidFieldFormat) {
			t.Errorf("DisallowIPv4LeadingZeros = %v, want ErrInvalidFieldFormat", err)
		}
		if err := ValidateFieldFormats(req, FieldInfoOptions{}, FieldInfoOptions{SkipReferencedTypesCheck: true}); err != nil {
			t.Errorf("SkipReferencedTypesCheck = %v, want nil", err)
		}

		emptyAny, _ := anypb.New(&emptypb.Empty{})
		req.Set(reqMD.Fields().ByName("payload"), protoreflect.ValueOfMessage(emptyAny.ProtoReflect()))
		req.Set(reqMD.Fields().ByName("next"), protoreflect.ValueOfMessage(req))
		if err := ValidateFieldFormats(req); err != nil {
			t.Errorf("cyclic message validation error = %v", err)
		}
		if err := ClearOutputOnly(req); err != nil {
			t.Errorf("cyclic ClearOutputOnly error = %v", err)
		}

		blankAny := &anypb.Any{}
		reqNoCycle := dynamicpb.NewMessage(reqMD)
		reqNoCycle.Set(reqMD.Fields().ByName("payload"), protoreflect.ValueOfMessage(blankAny.ProtoReflect()))
		if err := ValidateFieldFormats(reqNoCycle); !errors.Is(err, ErrInvalidReferencedType) {
			t.Errorf("blank Any type_url = %v, want ErrInvalidReferencedType", err)
		}

		if err := ValidateFieldFormats(nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("ValidateFieldFormats(nil) = %v, want ErrInvalidOption", err)
		}
		if err := ValidateFieldFormats(req, FieldInfoOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("FieldInfoOptions(invalid domain) = %v, want ErrInvalidOption", err)
		}
	})
}

func BenchmarkValidateFieldFormats(b *testing.B) {
	fd := buildBehaviorTestFile(b)
	reqMD := fd.Messages().ByName("Request")
	epMD := fd.Messages().ByName("Endpoint")
	req := dynamicpb.NewMessage(reqMD)
	setStr(req, "request_id", "f47ac10b-58cc-4372-a567-0e02b2c3d479")
	setStr(req, "any_ip", "1.22.233.40")
	ep := dynamicpb.NewMessage(epMD)
	setStr(ep, "ipv4", "10.0.0.1")
	setStr(ep, "ipv6", "2001:db8::1")
	req.Set(reqMD.Fields().ByName("primary"), protoreflect.ValueOfMessage(ep))

	b.ReportAllocs()
	for b.Loop() {
		if err := ValidateFieldFormats(req); err != nil {
			b.Fatalf("ValidateFieldFormats() error = %v", err)
		}
	}
}
