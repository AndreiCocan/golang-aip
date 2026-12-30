package aipproto

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/AndreiCocan/golang-aip/resourcename"
)

func buildResourceTestFiles(t *testing.T) (protoreflect.FileDescriptor, protoreflect.FileDescriptor) {
	t.Helper()

	commonOpts := &descriptorpb.FileOptions{}
	proto.SetExtension(commonOpts, annotations.E_ResourceDefinition, []*annotations.ResourceDescriptor{
		{
			Type:     "library.googleapis.com/Publisher",
			Pattern:  []string{"publishers/{publisher}"},
			Singular: "publisher",
			Plural:   "publishers",
		},
	})
	commonFDP := &descriptorpb.FileDescriptorProto{
		Name:       new("test/common.proto"),
		Package:    new("library.v1"),
		Syntax:     new("proto3"),
		Dependency: []string{"google/api/resource.proto"},
		Options:    commonOpts,
	}

	bookOpts := &descriptorpb.MessageOptions{}
	proto.SetExtension(bookOpts, annotations.E_Resource, &annotations.ResourceDescriptor{
		Type:     "library.googleapis.com/Book",
		Pattern:  []string{"publishers/{publisher}/books/{book}", "archives/{archive}/books/{book}"},
		Singular: "book",
		Plural:   "books",
		Style:    []annotations.ResourceDescriptor_Style{annotations.ResourceDescriptor_DECLARATIVE_FRIENDLY},
	})

	customNameOpts := &descriptorpb.MessageOptions{}
	proto.SetExtension(customNameOpts, annotations.E_Resource, &annotations.ResourceDescriptor{
		Type:      "library.googleapis.com/Review",
		Pattern:   []string{"publishers/{publisher}/books/{book}/reviews/{review}"},
		NameField: "resource_name",
		Singular:  "review",
		Plural:    "reviews",
	})

	parentRefOpts := &descriptorpb.FieldOptions{}
	proto.SetExtension(parentRefOpts, annotations.E_ResourceReference, &annotations.ResourceReference{
		ChildType: "library.googleapis.com/Book",
	})

	bookRefOpts := &descriptorpb.FieldOptions{}
	proto.SetExtension(bookRefOpts, annotations.E_ResourceReference, &annotations.ResourceReference{
		Type: "library.googleapis.com/Book",
	})

	anyRefOpts := &descriptorpb.FieldOptions{}
	proto.SetExtension(anyRefOpts, annotations.E_ResourceReference, &annotations.ResourceReference{
		Type: "*",
	})

	badRefBothOpts := &descriptorpb.FieldOptions{}
	proto.SetExtension(badRefBothOpts, annotations.E_ResourceReference, &annotations.ResourceReference{
		Type:      "library.googleapis.com/Book",
		ChildType: "library.googleapis.com/Book",
	})

	intRefOpts := &descriptorpb.FieldOptions{}
	proto.SetExtension(intRefOpts, annotations.E_ResourceReference, &annotations.ResourceReference{
		Type: "library.googleapis.com/Book",
	})

	libraryFDP := &descriptorpb.FileDescriptorProto{
		Name:       new("test/library.proto"),
		Package:    new("library.v1"),
		Syntax:     new("proto3"),
		Dependency: []string{"google/api/resource.proto", "test/common.proto"},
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
					},
				},
				NestedType: []*descriptorpb.DescriptorProto{
					{
						Name:    new("Review"),
						Options: customNameOpts,
						Field: []*descriptorpb.FieldDescriptorProto{
							{
								Name:     new("resource_name"),
								Number:   proto.Int32(1),
								Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
								Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
								JsonName: new("resourceName"),
							},
						},
					},
				},
			},
			{
				Name: new("Plain"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("parent"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("parent"),
						Options:  parentRefOpts,
					},
					{
						Name:     new("book"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("book"),
						Options:  bookRefOpts,
					},
					{
						Name:     new("any_resource"),
						Number:   proto.Int32(3),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("anyResource"),
						Options:  anyRefOpts,
					},
					{
						Name:     new("unannotated"),
						Number:   proto.Int32(4),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("unannotated"),
					},
					{
						Name:     new("bad_both"),
						Number:   proto.Int32(5),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("badBoth"),
						Options:  badRefBothOpts,
					},
					{
						Name:     new("bad_int_ref"),
						Number:   proto.Int32(6),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum(),
						JsonName: new("badIntRef"),
						Options:  intRefOpts,
					},
				},
			},
		},
	}

	files := new(protoregistry.Files)
	resolver := chainedResolver{local: files}

	commonFD, err := protodesc.NewFile(commonFDP, resolver)
	if err != nil {
		t.Fatalf("NewFile(common) error = %v", err)
	}
	if err := files.RegisterFile(commonFD); err != nil {
		t.Fatalf("RegisterFile(common) error = %v", err)
	}
	libraryFD, err := protodesc.NewFile(libraryFDP, resolver)
	if err != nil {
		t.Fatalf("NewFile(library) error = %v", err)
	}
	return commonFD, libraryFD
}

type chainedResolver struct {
	local *protoregistry.Files
}

func (c chainedResolver) FindFileByPath(path string) (protoreflect.FileDescriptor, error) {
	if fd, err := c.local.FindFileByPath(path); err == nil {
		return fd, nil
	}
	return protoregistry.GlobalFiles.FindFileByPath(path)
}

func (c chainedResolver) FindDescriptorByName(name protoreflect.FullName) (protoreflect.Descriptor, error) {
	if d, err := c.local.FindDescriptorByName(name); err == nil {
		return d, nil
	}
	return protoregistry.GlobalFiles.FindDescriptorByName(name)
}

func TestExtractResourceAndDeclarativeFriendly(t *testing.T) {
	_, libFD := buildResourceTestFiles(t)
	bookMD := libFD.Messages().ByName("Book")
	plainMD := libFD.Messages().ByName("Plain")
	reviewMD := bookMD.Messages().ByName("Review")

	desc, ok, err := ExtractResource(bookMD)
	if err != nil || !ok {
		t.Fatalf("ExtractResource(Book) = (%v, %v, %v)", desc, ok, err)
	}
	if desc.Type().String() != "library.googleapis.com/Book" {
		t.Errorf("Type = %q, want library.googleapis.com/Book", desc.Type())
	}
	if desc.PatternCount() != 2 || desc.Singular() != "book" || desc.Plural() != "books" {
		t.Errorf("unexpected descriptor metadata: patterns=%d singular=%q plural=%q", desc.PatternCount(), desc.Singular(), desc.Plural())
	}
	if !IsDeclarativeFriendly(bookMD) {
		t.Errorf("IsDeclarativeFriendly(Book) = false, want true")
	}

	reviewDesc, ok, err := ExtractResource(reviewMD)
	if err != nil || !ok {
		t.Fatalf("ExtractResource(Review) = (%v, %v, %v)", reviewDesc, ok, err)
	}
	if reviewDesc.NameField() != "resource_name" {
		t.Errorf("NameField = %q, want resource_name", reviewDesc.NameField())
	}
	if IsDeclarativeFriendly(reviewMD) {
		t.Errorf("IsDeclarativeFriendly(Review) = true, want false")
	}

	if d, ok, err := ExtractResource(plainMD); err != nil || ok || d != nil {
		t.Errorf("ExtractResource(Plain) = (%v, %v, %v), want (nil, false, nil)", d, ok, err)
	}
	if IsDeclarativeFriendly(plainMD) || IsDeclarativeFriendly(nil) {
		t.Errorf("IsDeclarativeFriendly(plain/nil) = true, want false")
	}
	if _, _, err := ExtractResource(nil); !errors.Is(err, ErrInvalidResource) {
		t.Errorf("ExtractResource(nil) error = %v, want ErrInvalidResource", err)
	}
}

func TestExtractResourceValidationAndOptions(t *testing.T) {
	buildMsg := func(rd *annotations.ResourceDescriptor, fields []*descriptorpb.FieldDescriptorProto) protoreflect.MessageDescriptor {
		t.Helper()
		opts := &descriptorpb.MessageOptions{}
		proto.SetExtension(opts, annotations.E_Resource, rd)
		fdp := &descriptorpb.FileDescriptorProto{
			Name:       new("test/res_opts.proto"),
			Package:    new("test.v1"),
			Syntax:     new("proto3"),
			Dependency: []string{"google/api/resource.proto"},
			MessageType: []*descriptorpb.DescriptorProto{
				{
					Name:    new("Item"),
					Options: opts,
					Field:   fields,
				},
			},
		}
		fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
		if err != nil {
			t.Fatalf("NewFile() error = %v", err)
		}
		return fd.Messages().ByName("Item")
	}

	strField := func(name string, label descriptorpb.FieldDescriptorProto_Label, typ descriptorpb.FieldDescriptorProto_Type) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{
			Name:     new(name),
			Number:   proto.Int32(1),
			Label:    label.Enum(),
			Type:     typ.Enum(),
			JsonName: new(name),
		}
	}

	noNameMD := buildMsg(&annotations.ResourceDescriptor{
		Type:     "example.com/Item",
		Pattern:  []string{"items/{item}"},
		Singular: "item",
		Plural:   "items",
	}, nil)

	if _, _, err := ExtractResource(noNameMD); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("missing name field error = %v, want ErrInvalidResource", err)
	}
	if _, ok, err := ExtractResource(noNameMD, ResourceOptions{SkipNameFieldCheck: true}); err != nil || !ok {
		t.Fatalf("ResourceOptions{SkipNameFieldCheck: true} = (%v, %v), want (true, nil)", ok, err)
	}

	intNameMD := buildMsg(&annotations.ResourceDescriptor{
		Type:     "example.com/Item",
		Pattern:  []string{"items/{item}"},
		Singular: "item",
		Plural:   "items",
	}, []*descriptorpb.FieldDescriptorProto{
		strField("name", descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL, descriptorpb.FieldDescriptorProto_TYPE_INT32),
	})
	if _, _, err := ExtractResource(intNameMD); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("non-string name field error = %v, want ErrInvalidResource", err)
	}

	repNameMD := buildMsg(&annotations.ResourceDescriptor{
		Type:     "example.com/Item",
		Pattern:  []string{"items/{item}"},
		Singular: "item",
		Plural:   "items",
	}, []*descriptorpb.FieldDescriptorProto{
		strField("name", descriptorpb.FieldDescriptorProto_LABEL_REPEATED, descriptorpb.FieldDescriptorProto_TYPE_STRING),
	})
	if _, _, err := ExtractResource(repNameMD); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("repeated name field error = %v, want ErrInvalidResource", err)
	}

	noSingPluralMD := buildMsg(&annotations.ResourceDescriptor{
		Type:    "example.com/Item",
		Pattern: []string{"items/{item}"},
	}, []*descriptorpb.FieldDescriptorProto{
		strField("name", descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL, descriptorpb.FieldDescriptorProto_TYPE_STRING),
	})
	if _, _, err := ExtractResource(noSingPluralMD); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("missing singular/plural error = %v, want ErrInvalidResource", err)
	}
	if _, ok, err := ExtractResource(noSingPluralMD, ResourceOptions{SkipSingularPluralCheck: true}); err != nil || !ok {
		t.Fatalf("ResourceOptions{SkipSingularPluralCheck: true} = (%v, %v), want (true, nil)", ok, err)
	}

	complexPatMD := buildMsg(&annotations.ResourceDescriptor{
		Type:     "example.com/Item",
		Pattern:  []string{"items/{a}~{b}"},
		Singular: "item",
		Plural:   "items",
	}, []*descriptorpb.FieldDescriptorProto{
		strField("name", descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL, descriptorpb.FieldDescriptorProto_TYPE_STRING),
	})
	if _, _, err := ExtractResource(complexPatMD); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("complex pattern without option error = %v, want ErrInvalidResource", err)
	}
	if _, ok, err := ExtractResource(complexPatMD,
		ResourceOptions{
			Pattern: resourcename.PatternOptions{
				AllowComplexSegments:       true,
				DisableStrictVariableNames: true,
			},
			ErrorDomain: "example.com",
			Field:       "name",
		},
	); err != nil || !ok {
		t.Fatalf("ResourceOptions(Pattern/ErrorDomain/Field) = (%v, %v), want (true, nil)", ok, err)
	}
	if _, ok, err := ExtractResource(complexPatMD,
		ResourceOptions{Pattern: resourcename.PatternOptions{AllowComplexSegments: true}},
		ResourceOptions{Pattern: resourcename.PatternOptions{DisableStrictVariableNames: true}},
	); err != nil || !ok {
		t.Fatalf("merged ResourceOptions = (%v, %v), want (true, nil)", ok, err)
	}
	if _, _, err := ExtractResource(complexPatMD, ResourceOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("invalid ErrorDomain error = %v, want ErrInvalidOption", err)
	}
	if _, _, err := ExtractResource(complexPatMD, ResourceOptions{Field: "   "}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("invalid Field error = %v, want ErrInvalidOption", err)
	}

	noPatternMD := buildMsg(&annotations.ResourceDescriptor{
		Type:     "example.com/Item",
		Singular: "item",
		Plural:   "items",
	}, []*descriptorpb.FieldDescriptorProto{
		strField("name", descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL, descriptorpb.FieldDescriptorProto_TYPE_STRING),
	})
	if _, _, err := ExtractResource(noPatternMD); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("no patterns error = %v, want ErrInvalidResource", err)
	}

	singletonMD := buildMsg(&annotations.ResourceDescriptor{
		Type:     "example.com/Settings",
		Pattern:  []string{"publishers/{publisher}/settings"},
		Singular: "settings",
		Plural:   "settings",
	}, []*descriptorpb.FieldDescriptorProto{
		strField("name", descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL, descriptorpb.FieldDescriptorProto_TYPE_STRING),
	})
	singletonDesc, ok, err := ExtractResource(singletonMD)
	if err != nil || !ok {
		t.Fatalf("ExtractResource(valid singleton) = (%v, %v, %v)", singletonDesc, ok, err)
	}
	if !singletonDesc.HasSingleton() {
		t.Errorf("singletonDesc.HasSingleton() = false, want true")
	}

	singletonMissingSingPluralMD := buildMsg(&annotations.ResourceDescriptor{
		Type:    "example.com/Settings",
		Pattern: []string{"publishers/{publisher}/settings"},
	}, []*descriptorpb.FieldDescriptorProto{
		strField("name", descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL, descriptorpb.FieldDescriptorProto_TYPE_STRING),
	})
	if _, _, err := ExtractResource(singletonMissingSingPluralMD, ResourceOptions{SkipSingularPluralCheck: true}); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("singleton missing singular/plural with SkipSingularPluralCheck = %v, want ErrInvalidResource", err)
	}
}

func TestExtractResourceReferenceAndRegistry(t *testing.T) {
	commonFD, libFD := buildResourceTestFiles(t)
	plainMD := libFD.Messages().ByName("Plain")

	parentRef, ok, err := ExtractResourceReference(plainMD.Fields().ByName("parent"))
	if err != nil || !ok || !parentRef.IsChildType() {
		t.Fatalf("ExtractResourceReference(parent) = (%v, %v, %v)", parentRef, ok, err)
	}
	bookRef, ok, err := ExtractResourceReference(plainMD.Fields().ByName("book"))
	if err != nil || !ok || !bookRef.IsType() {
		t.Fatalf("ExtractResourceReference(book) = (%v, %v, %v)", bookRef, ok, err)
	}
	anyRef, ok, err := ExtractResourceReference(plainMD.Fields().ByName("any_resource"))
	if err != nil || !ok || !anyRef.IsAny() {
		t.Fatalf("ExtractResourceReference(any) = (%v, %v, %v)", anyRef, ok, err)
	}
	if _, ok, err := ExtractResourceReference(plainMD.Fields().ByName("unannotated")); err != nil || ok {
		t.Fatalf("ExtractResourceReference(unannotated) = (%v, %v)", ok, err)
	}
	if _, _, err := ExtractResourceReference(plainMD.Fields().ByName("bad_both")); !errors.Is(err, ErrInvalidResourceReference) {
		t.Fatalf("ExtractResourceReference(bad_both) = %v, want ErrInvalidResourceReference", err)
	}
	if _, _, err := ExtractResourceReference(plainMD.Fields().ByName("bad_int_ref")); !errors.Is(err, ErrInvalidResourceReference) {
		t.Fatalf("ExtractResourceReference(bad_int_ref) = %v, want ErrInvalidResourceReference", err)
	}
	if _, _, err := ExtractResourceReference(nil); !errors.Is(err, ErrInvalidResourceReference) {
		t.Fatalf("ExtractResourceReference(nil) = %v, want ErrInvalidResourceReference", err)
	}

	defs, err := ExtractResourceDefinitions(commonFD)
	if err != nil || len(defs) != 1 || defs[0].Type().String() != "library.googleapis.com/Publisher" {
		t.Fatalf("ExtractResourceDefinitions(common) = (%v, %v)", defs, err)
	}
	if _, err := ExtractResourceDefinitions(nil); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("ExtractResourceDefinitions(nil) = %v, want ErrInvalidResource", err)
	}

	reg := MustNewResourceRegistry([]protoreflect.FileDescriptor{libFD})
	if reg.Len() != 3 {
		t.Fatalf("reg.Len() = %d, want 3", reg.Len())
	}

	var gotTypes []string
	for d := range reg.Descriptors() {
		gotTypes = append(gotTypes, d.Type().String())
	}
	wantTypes := []string{
		"library.googleapis.com/Publisher",
		"library.googleapis.com/Book",
		"library.googleapis.com/Review",
	}
	if diff := cmp.Diff(wantTypes, gotTypes); diff != "" {
		t.Errorf("Descriptors() order mismatch (-want +got):\n%s", diff)
	}

	if d, ok := reg.Lookup(resourcename.MustParseResourceType("library.googleapis.com/Book")); !ok || d == nil {
		t.Fatalf("Lookup(Book) failed")
	}

	parentPats, err := reg.ResolveReference(parentRef)
	if err != nil {
		t.Fatalf("ResolveReference(parentRef) error = %v", err)
	}
	gotParentPats := make([]string, len(parentPats))
	for i, p := range parentPats {
		gotParentPats[i] = p.String()
	}
	wantParentPats := []string{"publishers/{publisher}", "archives/{archive}"}
	if diff := cmp.Diff(wantParentPats, gotParentPats); diff != "" {
		t.Errorf("parent patterns mismatch (-want +got):\n%s", diff)
	}

	anyPats, err := reg.ResolveReference(anyRef)
	if err != nil || anyPats != nil {
		t.Errorf("ResolveReference(any) = (%v, %v), want (nil, nil)", anyPats, err)
	}

	var nilReg *ResourceRegistry
	if nilReg.Len() != 0 || len(slices.Collect(nilReg.Descriptors())) != 0 {
		t.Errorf("nil registry Len/Descriptors not zero")
	}
	if _, ok := nilReg.Lookup(resourcename.MustParseResourceType("library.googleapis.com/Book")); ok {
		t.Errorf("nil registry Lookup returned true")
	}
	if _, err := nilReg.ResolveReference(bookRef); !errors.Is(err, resourcename.ErrDescriptorNotFound) {
		t.Errorf("nil registry ResolveReference = %v, want ErrDescriptorNotFound", err)
	}

	dupOpts := &descriptorpb.FileOptions{}
	proto.SetExtension(dupOpts, annotations.E_ResourceDefinition, []*annotations.ResourceDescriptor{
		{
			Type:     "library.googleapis.com/Publisher",
			Pattern:  []string{"publishers/{publisher}"},
			Singular: "publisher",
			Plural:   "publishers",
		},
	})
	dupFD, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:       new("test/dup.proto"),
		Package:    new("library.v1"),
		Syntax:     new("proto3"),
		Dependency: []string{"google/api/resource.proto"},
		Options:    dupOpts,
	}, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatalf("NewFile(dup) error = %v", err)
	}
	if _, err := NewResourceRegistry([]protoreflect.FileDescriptor{commonFD, dupFD}); !errors.Is(err, ErrDuplicateResourceType) {
		t.Fatalf("duplicate resource type error = %v, want ErrDuplicateResourceType", err)
	}
	if _, err := NewResourceRegistry([]protoreflect.FileDescriptor{nil}); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("nil file error = %v, want ErrInvalidResource", err)
	}
}
