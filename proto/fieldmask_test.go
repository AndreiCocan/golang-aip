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
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
)

func buildBookTestDescriptor(tb testing.TB) (protoreflect.MessageDescriptor, protoreflect.MessageDescriptor) {
	tb.Helper()

	behaviorOpts := func(bs ...annotations.FieldBehavior) *descriptorpb.FieldOptions {
		o := &descriptorpb.FieldOptions{}
		proto.SetExtension(o, annotations.E_FieldBehavior, bs)
		return o
	}

	fdp := &descriptorpb.FileDescriptorProto{
		Name:       new("test/book_fm.proto"),
		Package:    new("test.v1"),
		Syntax:     new("proto3"),
		Dependency: []string{"google/api/field_behavior.proto"},
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: new("Author"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("given_name"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("givenName"),
						Options:  behaviorOpts(annotations.FieldBehavior_REQUIRED),
					},
					{
						Name:     new("family_name"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("familyName"),
						Options:  behaviorOpts(annotations.FieldBehavior_OPTIONAL),
					},
					{
						Name:     new("created_by"),
						Number:   proto.Int32(3),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("createdBy"),
						Options:  behaviorOpts(annotations.FieldBehavior_OUTPUT_ONLY),
					},
					{
						Name:     new("secret_token"),
						Number:   proto.Int32(4),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("secretToken"),
						Options:  behaviorOpts(annotations.FieldBehavior_INPUT_ONLY),
					},
				},
			},
			{
				Name: new("Meta"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("note"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("note"),
					},
					{
						Name:     new("score"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum(),
						JsonName: new("score"),
					},
				},
			},
			{
				Name: new("Book"),
				OneofDecl: []*descriptorpb.OneofDescriptorProto{
					{Name: new("source")},
					{Name: new("_optional_rating")},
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
								Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
								JsonName: new("value"),
							},
						},
					},
					{
						Name:    new("MetasEntry"),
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
								TypeName: new(".test.v1.Meta"),
								JsonName: new("value"),
							},
						},
					},
				},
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
						Name:     new("title"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("title"),
						Options:  behaviorOpts(annotations.FieldBehavior_REQUIRED),
					},
					{
						Name:     new("immutable_code"),
						Number:   proto.Int32(3),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("immutableCode"),
						Options:  behaviorOpts(annotations.FieldBehavior_IMMUTABLE),
					},
					{
						Name:     new("create_time_str"),
						Number:   proto.Int32(4),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("createTimeStr"),
						Options:  behaviorOpts(annotations.FieldBehavior_OUTPUT_ONLY),
					},
					{
						Name:     new("password"),
						Number:   proto.Int32(5),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("password"),
						Options:  behaviorOpts(annotations.FieldBehavior_INPUT_ONLY),
					},
					{
						Name:     new("author"),
						Number:   proto.Int32(6),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".test.v1.Author"),
						JsonName: new("author"),
					},
					{
						Name:     new("tags"),
						Number:   proto.Int32(7),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("tags"),
					},
					{
						Name:     new("coauthors"),
						Number:   proto.Int32(8),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".test.v1.Author"),
						JsonName: new("coauthors"),
					},
					{
						Name:     new("labels"),
						Number:   proto.Int32(9),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".test.v1.Book.LabelsEntry"),
						JsonName: new("labels"),
					},
					{
						Name:     new("metas"),
						Number:   proto.Int32(10),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".test.v1.Book.MetasEntry"),
						JsonName: new("metas"),
					},
					{
						Name:       new("isbn"),
						Number:     proto.Int32(11),
						Label:      descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:       descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						OneofIndex: proto.Int32(0),
						JsonName:   new("isbn"),
					},
					{
						Name:       new("url"),
						Number:     proto.Int32(12),
						Label:      descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:       descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						OneofIndex: proto.Int32(0),
						JsonName:   new("url"),
					},
					{
						Name:           new("optional_rating"),
						Number:         proto.Int32(13),
						Label:          descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:           descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum(),
						OneofIndex:     proto.Int32(1),
						Proto3Optional: new(true),
						JsonName:       new("optionalRating"),
					},
					{
						Name:     new("raw_cover"),
						Number:   proto.Int32(14),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_BYTES.Enum(),
						JsonName: new("rawCover"),
					},
				},
			},
			{
				Name: new("Other"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     new("other_field"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: new("otherField"),
					},
				},
			},
		},
	}

	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		tb.Fatalf("NewFile(book_fm) error = %v", err)
	}
	return fd.Messages().ByName("Book"), fd.Messages().ByName("Other")
}

func setStr(m *dynamicpb.Message, name, val string) {
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(name))
	m.Set(fd, protoreflect.ValueOfString(val))
}

func getStr(m *dynamicpb.Message, name string) string {
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(name))
	return m.Get(fd).String()
}

func hasField(m *dynamicpb.Message, name string) bool {
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(name))
	return m.Has(fd)
}

func TestFromAndToFieldMaskFourStates(t *testing.T) {
	tests := []struct {
		name     string
		fm       *fieldmaskpb.FieldMask
		wantMask fields.Mask
		wantNil  bool
	}{
		{name: "omitted", fm: nil, wantMask: fields.Omitted(), wantNil: true},
		{name: "empty", fm: &fieldmaskpb.FieldMask{}, wantMask: fields.Empty()},
		{name: "wildcard", fm: &fieldmaskpb.FieldMask{Paths: []string{"*"}}, wantMask: fields.Wildcard()},
		{name: "paths", fm: &fieldmaskpb.FieldMask{Paths: []string{"title", "author.given_name"}}, wantMask: fields.MustParse("title,author.given_name")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mask, err := FromFieldMask(tc.fm)
			if err != nil {
				t.Fatalf("FromFieldMask() error = %v", err)
			}
			if !mask.Equal(tc.wantMask) {
				t.Fatalf("mask = %v, want %v", mask, tc.wantMask)
			}
			back := ToFieldMask(mask)
			if tc.wantNil {
				if back != nil {
					t.Fatalf("ToFieldMask() = %v, want nil", back)
				}
				return
			}
			if back == nil {
				t.Fatalf("ToFieldMask() = nil, want non-nil")
			}
			if diff := cmp.Diff(tc.fm.GetPaths(), back.GetPaths()); diff != "" {
				t.Errorf("paths mismatch (-want +got):\n%s", diff)
			}
		})
	}

	if _, err := FromFieldMask(nil, fields.ParseOptions{MaxPaths: -1}); !errors.Is(err, fields.ErrInvalidOption) {
		t.Fatalf("FromFieldMask(nil, bad opt) = %v, want fields.ErrInvalidOption", err)
	}
	if _, err := FromFieldMask(&fieldmaskpb.FieldMask{Paths: []string{"tags.0"}}); !errors.Is(err, fields.ErrRepeatedIndexNotAllowed) {
		t.Fatalf("FromFieldMask(index) = %v, want ErrRepeatedIndexNotAllowed", err)
	}
}

func TestPopulatedTruthyAndChangedFuncs(t *testing.T) {
	bookMD, otherMD := buildBookTestDescriptor(t)
	authorMD := bookMD.ParentFile().Messages().ByName("Author")

	existing := dynamicpb.NewMessage(bookMD)
	setStr(existing, "title", "Old")
	setStr(existing, "immutable_code", "ABC")
	existing.Set(bookMD.Fields().ByName("optional_rating"), protoreflect.ValueOfInt32(0))
	emptyAuthor := dynamicpb.NewMessage(authorMD)
	existing.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(emptyAuthor))

	popFn, err := PopulatedFunc(existing)
	if err != nil {
		t.Fatalf("PopulatedFunc() error = %v", err)
	}
	truthyFn, err := TruthyFunc(existing)
	if err != nil {
		t.Fatalf("TruthyFunc() error = %v", err)
	}

	if !popFn("optional_rating") || truthyFn("optional_rating") {
		t.Errorf("optional zero int32: populated=%v truthy=%v, want true/false", popFn("optional_rating"), truthyFn("optional_rating"))
	}
	if !popFn("author") || truthyFn("author") {
		t.Errorf("empty submessage: populated=%v truthy=%v, want true/false", popFn("author"), truthyFn("author"))
	}
	if !popFn("title") || !truthyFn("title") {
		t.Errorf("non-empty string: populated=%v truthy=%v, want true/true", popFn("title"), truthyFn("title"))
	}
	if popFn("unknown") || truthyFn("unknown") {
		t.Errorf("unknown path returned true")
	}

	updated := proto.Clone(existing).(*dynamicpb.Message)
	setStr(updated, "title", "New")
	changedFn, err := ChangedFunc(existing, updated)
	if err != nil {
		t.Fatalf("ChangedFunc() error = %v", err)
	}
	if !changedFn("title") || changedFn("immutable_code") || changedFn("optional_rating") {
		t.Errorf("changedFn results unexpected: title=%v immutable=%v opt=%v", changedFn("title"), changedFn("immutable_code"), changedFn("optional_rating"))
	}

	if _, err := PopulatedFunc(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("PopulatedFunc(nil) = %v, want ErrInvalidOption", err)
	}
	if _, err := TruthyFunc(nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("TruthyFunc(nil) = %v, want ErrInvalidOption", err)
	}
	if _, err := ChangedFunc(existing, dynamicpb.NewMessage(otherMD)); !errors.Is(err, ErrMessageTypeMismatch) {
		t.Errorf("ChangedFunc(mismatch) = %v, want ErrMessageTypeMismatch", err)
	}
}

func TestMergeUpdateAndPruneToReadPlan(t *testing.T) {
	bookMD, otherMD := buildBookTestDescriptor(t)
	authorMD := bookMD.ParentFile().Messages().ByName("Author")
	metaMD := bookMD.ParentFile().Messages().ByName("Meta")
	schema := MustFieldSchema(bookMD)

	makeFullBook := func(title, given, family, createdBy, secret string) *dynamicpb.Message {
		b := dynamicpb.NewMessage(bookMD)
		setStr(b, "name", "publishers/1/books/1")
		setStr(b, "title", title)
		setStr(b, "immutable_code", "ORIG")
		setStr(b, "create_time_str", "2026-01-01T00:00:00Z")
		setStr(b, "password", "top-secret")
		setStr(b, "isbn", "978-0")
		b.Set(bookMD.Fields().ByName("raw_cover"), protoreflect.ValueOfBytes([]byte{1, 2, 3}))

		a := dynamicpb.NewMessage(authorMD)
		setStr(a, "given_name", given)
		setStr(a, "family_name", family)
		setStr(a, "created_by", createdBy)
		setStr(a, "secret_token", secret)
		b.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(a))

		tags := b.Mutable(bookMD.Fields().ByName("tags")).List()
		tags.Append(protoreflect.ValueOfString("sci-fi"))

		co := b.Mutable(bookMD.Fields().ByName("coauthors")).List()
		co1 := dynamicpb.NewMessage(authorMD)
		setStr(co1, "given_name", "Bob")
		setStr(co1, "family_name", "Jones")
		co.Append(protoreflect.ValueOfMessage(co1))

		labels := b.Mutable(bookMD.Fields().ByName("labels")).Map()
		labels.Set(protoreflect.ValueOfString("env").MapKey(), protoreflect.ValueOfString("prod"))
		labels.Set(protoreflect.ValueOfString("tier").MapKey(), protoreflect.ValueOfString("gold"))

		metas := b.Mutable(bookMD.Fields().ByName("metas")).Map()
		m1 := dynamicpb.NewMessage(metaMD)
		setStr(m1, "note", "first")
		m1.Set(metaMD.Fields().ByName("score"), protoreflect.ValueOfInt32(10))
		metas.Set(protoreflect.ValueOfString("k1").MapKey(), protoreflect.ValueOfMessage(m1))
		return b
	}

	t.Run("partial_merge_ignores_output_only_and_clears_unset_src", func(t *testing.T) {
		dst := makeFullBook("Old Title", "Alice", "Smith", "sys", "s1")
		src := dynamicpb.NewMessage(bookMD)
		setStr(src, "title", "New Title")
		setStr(src, "create_time_str", "hacked")
		srcAuthor := dynamicpb.NewMessage(authorMD)
		setStr(srcAuthor, "given_name", "Alicia")
		setStr(srcAuthor, "created_by", "attacker")
		src.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(srcAuthor))

		plan, err := schema.ResolveUpdate(fields.MustParse("title,author,create_time_str,tags"))
		if err != nil {
			t.Fatalf("ResolveUpdate() error = %v", err)
		}
		if err := MergeUpdate(dst, src, plan); err != nil {
			t.Fatalf("MergeUpdate() error = %v", err)
		}
		if getStr(dst, "title") != "New Title" {
			t.Errorf("title = %q, want New Title", getStr(dst, "title"))
		}
		if getStr(dst, "create_time_str") != "2026-01-01T00:00:00Z" {
			t.Errorf("output-only create_time_str was modified: %q", getStr(dst, "create_time_str"))
		}
		gotAuthor := dst.Get(bookMD.Fields().ByName("author")).Message().(*dynamicpb.Message)
		if getStr(gotAuthor, "given_name") != "Alicia" || getStr(gotAuthor, "family_name") != "" || getStr(gotAuthor, "created_by") != "sys" {
			t.Errorf("author = (%q, %q, %q), want (Alicia, '', sys)", getStr(gotAuthor, "given_name"), getStr(gotAuthor, "family_name"), getStr(gotAuthor, "created_by"))
		}
		if hasField(dst, "tags") {
			t.Errorf("tags should have been cleared because unset in src")
		}
	})

	t.Run("wildcard_full_replace_with_oneof_and_defensive_clone", func(t *testing.T) {
		dst := makeFullBook("Old", "Alice", "Smith", "sys", "s1")
		src := dynamicpb.NewMessage(bookMD)
		setStr(src, "title", "Replaced")
		setStr(src, "url", "https://example.com")
		cover := []byte{9, 8, 7}
		src.Set(bookMD.Fields().ByName("raw_cover"), protoreflect.ValueOfBytes(cover))

		plan, err := schema.ResolveUpdate(fields.Wildcard())
		if err != nil {
			t.Fatalf("ResolveUpdate(*) error = %v", err)
		}
		if err := MergeUpdate(dst, src, plan); err != nil {
			t.Fatalf("MergeUpdate(*) error = %v", err)
		}
		cover[0] = 0
		if dst.Get(bookMD.Fields().ByName("raw_cover")).Bytes()[0] != 9 {
			t.Errorf("bytes slice was not defensively cloned")
		}
		if getStr(dst, "url") != "https://example.com" || hasField(dst, "isbn") {
			t.Errorf("oneof mismatch: url=%q hasIsbn=%v", getStr(dst, "url"), hasField(dst, "isbn"))
		}
		if getStr(dst, "immutable_code") != "ORIG" || getStr(dst, "name") != "publishers/1/books/1" {
			t.Errorf("immutable/identifier overwritten during full replace")
		}
	})

	t.Run("map_key_merge_and_unsupported_collection_wildcard", func(t *testing.T) {
		dst := makeFullBook("Old", "Alice", "Smith", "sys", "s1")
		src := dynamicpb.NewMessage(bookMD)
		srcLabels := src.Mutable(bookMD.Fields().ByName("labels")).Map()
		srcLabels.Set(protoreflect.ValueOfString("env").MapKey(), protoreflect.ValueOfString("staging"))
		srcMetas := src.Mutable(bookMD.Fields().ByName("metas")).Map()
		m1 := dynamicpb.NewMessage(metaMD)
		setStr(m1, "note", "updated")
		srcMetas.Set(protoreflect.ValueOfString("k1").MapKey(), protoreflect.ValueOfMessage(m1))

		mask := fields.MustParse("labels.env,labels.tier,metas.k1.note", fields.ParseOptions{AllowMapKeys: true})
		plan, err := schema.ResolveUpdate(mask, fields.UpdateOptions{AllowMapKeys: true})
		if err != nil {
			t.Fatalf("ResolveUpdate(map keys) error = %v", err)
		}
		if err := MergeUpdate(dst, src, plan); err != nil {
			t.Fatalf("MergeUpdate(map keys) error = %v", err)
		}
		dstLabels := dst.Get(bookMD.Fields().ByName("labels")).Map()
		if dstLabels.Get(protoreflect.ValueOfString("env").MapKey()).String() != "staging" {
			t.Errorf("labels.env not updated")
		}
		if dstLabels.Has(protoreflect.ValueOfString("tier").MapKey()) {
			t.Errorf("labels.tier should be cleared")
		}
		dstMeta := dst.Get(bookMD.Fields().ByName("metas")).Map().Get(protoreflect.ValueOfString("k1").MapKey()).Message().(*dynamicpb.Message)
		if getStr(dstMeta, "note") != "updated" || dstMeta.Get(metaMD.Fields().ByName("score")).Int() != 10 {
			t.Errorf("metas.k1 partial merge failed: note=%q score=%d", getStr(dstMeta, "note"), dstMeta.Get(metaMD.Fields().ByName("score")).Int())
		}

		wildMask := fields.MustParse("coauthors.*.given_name", fields.ParseOptions{AllowCollectionWildcards: true})
		wildPlan, err := schema.ResolveUpdate(wildMask, fields.UpdateOptions{AllowCollectionWildcards: true})
		if err != nil {
			t.Fatalf("ResolveUpdate(collection wildcard) error = %v", err)
		}
		if err := MergeUpdate(dst, src, wildPlan); !errors.Is(err, ErrUnsupportedMaskPath) {
			t.Fatalf("MergeUpdate(collection wildcard) = %v, want ErrUnsupportedMaskPath", err)
		}
	})

	t.Run("prune_to_read_plan_strips_input_only_and_supports_wildcards", func(t *testing.T) {
		msg := makeFullBook("Dune", "Frank", "Herbert", "sys", "s1")
		allPlan, err := schema.ResolveRead(fields.Omitted())
		if err != nil {
			t.Fatalf("ResolveRead(omitted) error = %v", err)
		}
		if err := PruneToReadPlan(msg, allPlan); err != nil {
			t.Fatalf("PruneToReadPlan(all) error = %v", err)
		}
		if hasField(msg, "password") {
			t.Errorf("input-only password was not pruned")
		}
		a := msg.Get(bookMD.Fields().ByName("author")).Message().(*dynamicpb.Message)
		if hasField(a, "secret_token") || getStr(a, "given_name") != "Frank" {
			t.Errorf("nested input-only pruning failed")
		}

		msg2 := makeFullBook("Dune", "Frank", "Herbert", "sys", "s1")
		mask := fields.MustParse("title,coauthors.*.given_name,labels.env,metas.*.note", fields.ParseOptions{AllowMapKeys: true, AllowCollectionWildcards: true})
		readPlan, err := schema.ResolveRead(mask, fields.ReadOptions{AllowMapKeys: true, AllowCollectionWildcards: true})
		if err != nil {
			t.Fatalf("ResolveRead(mask) error = %v", err)
		}
		if err := PruneToReadPlan(msg2, readPlan); err != nil {
			t.Fatalf("PruneToReadPlan(mask) error = %v", err)
		}
		if getStr(msg2, "title") != "Dune" || hasField(msg2, "tags") || hasField(msg2, "author") {
			t.Errorf("top-level pruning mismatch")
		}
		co0 := msg2.Get(bookMD.Fields().ByName("coauthors")).List().Get(0).Message().(*dynamicpb.Message)
		if getStr(co0, "given_name") != "Bob" || hasField(co0, "family_name") {
			t.Errorf("repeated wildcard pruning mismatch: given=%q hasFamily=%v", getStr(co0, "given_name"), hasField(co0, "family_name"))
		}
		lbls := msg2.Get(bookMD.Fields().ByName("labels")).Map()
		if lbls.Len() != 1 || !lbls.Has(protoreflect.ValueOfString("env").MapKey()) {
			t.Errorf("map key pruning mismatch: len=%d", lbls.Len())
		}
		mk1 := msg2.Get(bookMD.Fields().ByName("metas")).Map().Get(protoreflect.ValueOfString("k1").MapKey()).Message().(*dynamicpb.Message)
		if getStr(mk1, "note") != "first" || hasField(mk1, "score") {
			t.Errorf("map wildcard pruning mismatch")
		}
	})

	t.Run("nil_and_mismatch_errors", func(t *testing.T) {
		dst := dynamicpb.NewMessage(bookMD)
		src := dynamicpb.NewMessage(bookMD)
		other := dynamicpb.NewMessage(otherMD)
		upPlan, _ := schema.ResolveUpdate(fields.Empty())
		rdPlan, _ := schema.ResolveRead(fields.Omitted())

		if err := MergeUpdate(nil, src, upPlan); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("MergeUpdate(nil dst) = %v, want ErrInvalidOption", err)
		}
		if err := MergeUpdate(dst, nil, upPlan); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("MergeUpdate(nil src) = %v, want ErrInvalidOption", err)
		}
		if err := MergeUpdate(dst, src, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("MergeUpdate(nil plan) = %v, want ErrInvalidOption", err)
		}
		if err := MergeUpdate(dst, other, upPlan); !errors.Is(err, ErrMessageTypeMismatch) {
			t.Errorf("MergeUpdate(mismatch) = %v, want ErrMessageTypeMismatch", err)
		}
		if err := PruneToReadPlan(nil, rdPlan); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("PruneToReadPlan(nil msg) = %v, want ErrInvalidOption", err)
		}
		if err := PruneToReadPlan(dst, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("PruneToReadPlan(nil plan) = %v, want ErrInvalidOption", err)
		}
		if err := PruneToReadPlan(other, rdPlan); !errors.Is(err, ErrMessageTypeMismatch) {
			t.Errorf("PruneToReadPlan(mismatch) = %v, want ErrMessageTypeMismatch", err)
		}
	})

	t.Run("omitted_mask_nested_clear_aliasing_and_empty_prune", func(t *testing.T) {
		dst := makeFullBook("Old", "Alice", "Smith", "sys", "s1")
		src := dynamicpb.NewMessage(bookMD)
		setStr(src, "title", "Omitted Update")
		popFn, err := PopulatedFunc(src)
		if err != nil {
			t.Fatalf("PopulatedFunc() error = %v", err)
		}
		omittedPlan, err := schema.ResolveUpdate(fields.Omitted(), fields.UpdateOptions{Populated: popFn})
		if err != nil {
			t.Fatalf("ResolveUpdate(omitted) error = %v", err)
		}
		if err := MergeUpdate(dst, src, omittedPlan); err != nil {
			t.Fatalf("MergeUpdate(omitted) error = %v", err)
		}
		if getStr(dst, "title") != "Omitted Update" || !hasField(dst, "tags") {
			t.Errorf("omitted merge failed: title=%q hasTags=%v", getStr(dst, "title"), hasField(dst, "tags"))
		}

		subClearPlan, err := schema.ResolveUpdate(fields.MustParse("author.given_name"))
		if err != nil {
			t.Fatalf("ResolveUpdate(author.given_name) error = %v", err)
		}
		if err := MergeUpdate(dst, dynamicpb.NewMessage(bookMD), subClearPlan); err != nil {
			t.Fatalf("MergeUpdate(nested clear) error = %v", err)
		}
		gotAuthor := dst.Get(bookMD.Fields().ByName("author")).Message().(*dynamicpb.Message)
		if getStr(gotAuthor, "given_name") != "" || getStr(gotAuthor, "family_name") != "Smith" {
			t.Errorf("nested clear mismatch: given=%q family=%q", getStr(gotAuthor, "given_name"), getStr(gotAuthor, "family_name"))
		}

		emptyDst := dynamicpb.NewMessage(bookMD)
		if err := MergeUpdate(emptyDst, dynamicpb.NewMessage(bookMD), subClearPlan); err != nil {
			t.Fatalf("MergeUpdate(both empty nested) error = %v", err)
		}
		if hasField(emptyDst, "author") {
			t.Errorf("MergeUpdate allocated empty nested author when unset in both")
		}

		if err := MergeUpdate(dst, dst, omittedPlan); err != nil {
			t.Fatalf("MergeUpdate(self alias) error = %v", err)
		}
		if getStr(dst, "title") != "Omitted Update" {
			t.Errorf("self-alias merge corrupted title: %q", getStr(dst, "title"))
		}

		emptyReadPlan, err := schema.ResolveRead(fields.Empty(), fields.ReadOptions{DisableEmptyMaskAsAll: true})
		if err != nil {
			t.Fatalf("ResolveRead(empty) error = %v", err)
		}
		if err := PruneToReadPlan(dst, emptyReadPlan); err != nil {
			t.Fatalf("PruneToReadPlan(empty) error = %v", err)
		}
		if hasField(dst, "title") || hasField(dst, "author") || hasField(dst, "tags") {
			t.Errorf("empty read plan should clear all fields")
		}
	})
}

func BenchmarkFromFieldMask(b *testing.B) {
	fm := &fieldmaskpb.FieldMask{
		Paths: []string{"title", "author.given_name", "author.family_name", "tags", "labels"},
	}
	b.ReportAllocs()
	for b.Loop() {
		m, err := FromFieldMask(fm)
		if err != nil || m.Len() != 5 {
			b.Fatalf("FromFieldMask() = (%v, %v)", m, err)
		}
	}
}

func BenchmarkToFieldMask(b *testing.B) {
	mask := fields.MustParse("title,author.given_name,author.family_name,tags,labels")
	b.ReportAllocs()
	for b.Loop() {
		fm := ToFieldMask(mask)
		if len(fm.GetPaths()) != 5 {
			b.Fatalf("ToFieldMask() = %v", fm)
		}
	}
}

func BenchmarkMergeUpdate(b *testing.B) {
	bookMD, _ := buildBookTestDescriptor(b)
	authorMD := bookMD.ParentFile().Messages().ByName("Author")
	schema := MustFieldSchema(bookMD)
	plan, err := schema.ResolveUpdate(fields.MustParse("title,author.given_name,tags"))
	if err != nil {
		b.Fatalf("ResolveUpdate() error = %v", err)
	}

	dst := dynamicpb.NewMessage(bookMD)
	setStr(dst, "name", "publishers/1/books/1")
	setStr(dst, "title", "Old")
	dstAuthor := dynamicpb.NewMessage(authorMD)
	setStr(dstAuthor, "given_name", "Alice")
	setStr(dstAuthor, "family_name", "Smith")
	dst.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(dstAuthor))

	src := dynamicpb.NewMessage(bookMD)
	setStr(src, "title", "New")
	srcAuthor := dynamicpb.NewMessage(authorMD)
	setStr(srcAuthor, "given_name", "Alicia")
	src.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(srcAuthor))
	src.Mutable(bookMD.Fields().ByName("tags")).List().Append(protoreflect.ValueOfString("sci-fi"))

	b.ReportAllocs()
	for b.Loop() {
		if err := MergeUpdate(dst, src, plan); err != nil {
			b.Fatalf("MergeUpdate() error = %v", err)
		}
	}
}

func BenchmarkPruneToReadPlan(b *testing.B) {
	bookMD, _ := buildBookTestDescriptor(b)
	authorMD := bookMD.ParentFile().Messages().ByName("Author")
	schema := MustFieldSchema(bookMD)
	plan, err := schema.ResolveRead(fields.MustParse("title,author.given_name,labels.env", fields.ParseOptions{AllowMapKeys: true}), fields.ReadOptions{AllowMapKeys: true})
	if err != nil {
		b.Fatalf("ResolveRead() error = %v", err)
	}

	base := dynamicpb.NewMessage(bookMD)
	setStr(base, "name", "publishers/1/books/1")
	setStr(base, "title", "Dune")
	setStr(base, "password", "secret")
	a := dynamicpb.NewMessage(authorMD)
	setStr(a, "given_name", "Frank")
	setStr(a, "family_name", "Herbert")
	base.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(a))
	labels := base.Mutable(bookMD.Fields().ByName("labels")).Map()
	labels.Set(protoreflect.ValueOfString("env").MapKey(), protoreflect.ValueOfString("prod"))
	labels.Set(protoreflect.ValueOfString("tier").MapKey(), protoreflect.ValueOfString("gold"))

	msg := proto.Clone(base).(*dynamicpb.Message)
	b.ReportAllocs()
	for b.Loop() {
		if err := PruneToReadPlan(msg, plan); err != nil {
			b.Fatalf("PruneToReadPlan() error = %v", err)
		}
	}
}

func planPathStrings(plan *fields.UpdatePlan) []string {
	var out []string
	for p := range plan.Paths() {
		out = append(out, p.String())
	}
	return out
}

func TestResolveUpdate(t *testing.T) {
	bookMD, otherMD := buildBookTestDescriptor(t)
	authorMD := bookMD.ParentFile().Messages().ByName("Author")
	schema := MustFieldSchema(bookMD)
	otherSchema := MustFieldSchema(otherMD)

	makeExisting := func() *dynamicpb.Message {
		b := dynamicpb.NewMessage(bookMD)
		setStr(b, "name", "publishers/1/books/1")
		setStr(b, "title", "Dune")
		setStr(b, "immutable_code", "ORIG")
		setStr(b, "create_time_str", "2026-01-01T00:00:00Z")
		setStr(b, "isbn", "978-0")
		b.Set(bookMD.Fields().ByName("optional_rating"), protoreflect.ValueOfInt32(5))
		a := dynamicpb.NewMessage(authorMD)
		setStr(a, "given_name", "Frank")
		setStr(a, "family_name", "Herbert")
		b.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(a))
		return b
	}

	var typedNilDynamic *dynamicpb.Message
	var typedNilWrapper *wrapperspb.StringValue

	t.Run("validation_and_option_errors", func(t *testing.T) {
		ex := makeExisting()
		up := makeExisting()
		other := dynamicpb.NewMessage(otherMD)

		cases := []struct {
			name     string
			schema   *fields.Schema
			existing proto.Message
			updated  proto.Message
			mask     *fieldmaskpb.FieldMask
			opts     []UpdateOptions
			wantErr  error
		}{
			{name: "nil_schema", schema: nil, existing: ex, updated: up, wantErr: fields.ErrInvalidSchema},
			{name: "nil_updated", schema: schema, existing: ex, updated: nil, wantErr: ErrInvalidOption},
			{name: "typed_nil_updated", schema: schema, existing: ex, updated: typedNilDynamic, wantErr: ErrInvalidOption},
			{name: "nil_existing_default", schema: schema, existing: nil, updated: up, wantErr: ErrInvalidOption},
			{name: "typed_nil_existing_default", schema: schema, existing: typedNilDynamic, updated: up, wantErr: ErrInvalidOption},
			{name: "typed_nil_existing_allow_missing", schema: schema, existing: typedNilWrapper, updated: up, opts: []UpdateOptions{{AllowMissingCreate: true}}, wantErr: ErrInvalidOption},
			{name: "typed_nil_existing_skip_immutable", schema: schema, existing: typedNilDynamic, updated: up, opts: []UpdateOptions{{SkipImmutableCheck: true}}, wantErr: ErrInvalidOption},
			{name: "negative_max_paths", schema: schema, existing: ex, updated: up, opts: []UpdateOptions{{MaxPaths: -1}}, wantErr: ErrInvalidOption},
			{name: "negative_max_depth", schema: schema, existing: ex, updated: up, opts: []UpdateOptions{{MaxDepth: -1}}, wantErr: ErrInvalidOption},
			{name: "invalid_error_domain", schema: schema, existing: ex, updated: up, opts: []UpdateOptions{{ErrorDomain: "bad domain"}}, wantErr: ErrInvalidOption},
			{name: "blank_field", schema: schema, existing: ex, updated: up, opts: []UpdateOptions{{Field: "   "}}, wantErr: ErrInvalidOption},
			{name: "invalid_utf8_field", schema: schema, existing: ex, updated: up, opts: []UpdateOptions{{Field: "\xff"}}, wantErr: ErrInvalidOption},
			{name: "message_type_mismatch", schema: schema, existing: ex, updated: other, wantErr: ErrMessageTypeMismatch},
			{name: "schema_message_mismatch", schema: otherSchema, existing: ex, updated: up, wantErr: ErrMessageTypeMismatch},
			{name: "disable_wildcard", schema: schema, existing: ex, updated: up, mask: &fieldmaskpb.FieldMask{Paths: []string{"*"}}, opts: []UpdateOptions{{DisableWildcard: true}}, wantErr: fields.ErrWildcardNotAllowed},
			{name: "max_paths_exceeded", schema: schema, existing: ex, updated: up, mask: &fieldmaskpb.FieldMask{Paths: []string{"title", "tags"}}, opts: []UpdateOptions{{MaxPaths: 1}}, wantErr: fields.ErrTooManyPaths},
			{name: "max_depth_exceeded", schema: schema, existing: ex, updated: up, mask: &fieldmaskpb.FieldMask{Paths: []string{"author.given_name"}}, opts: []UpdateOptions{{MaxDepth: 1}}, wantErr: fields.ErrTooDeep},
			{name: "map_key_disallowed_by_default", schema: schema, existing: ex, updated: up, mask: &fieldmaskpb.FieldMask{Paths: []string{"labels.env"}}, wantErr: fields.ErrMapKeyNotAllowed},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := ResolveUpdate(tc.schema, tc.existing, tc.updated, tc.mask, tc.opts...); !errors.Is(err, tc.wantErr) {
					t.Fatalf("ResolveUpdate() error = %v, want %v", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("error_domain_and_field_propagation", func(t *testing.T) {
		ex := makeExisting()
		up := makeExisting()
		opt := UpdateOptions{ErrorDomain: "library.example.com", Field: "update_mask"}

		syntaxErr := func() error {
			_, err := ResolveUpdate(schema, ex, up, &fieldmaskpb.FieldMask{Paths: []string{"tags.0"}}, opt)
			return err
		}()
		if !errors.Is(syntaxErr, fields.ErrRepeatedIndexNotAllowed) {
			t.Fatalf("syntax error = %v, want ErrRepeatedIndexNotAllowed", syntaxErr)
		}
		if info, ok := aipstatus.DetailAs[aipstatus.ErrorInfo](syntaxErr); !ok || info.Domain != "library.example.com" {
			t.Errorf("syntax ErrorInfo = (%+v, %v)", info, ok)
		}
		if br, ok := aipstatus.DetailAs[aipstatus.BadRequest](syntaxErr); !ok || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != "update_mask" {
			t.Errorf("syntax BadRequest = (%+v, %v)", br, ok)
		}

		unknownErr := func() error {
			_, err := ResolveUpdate(schema, ex, up, &fieldmaskpb.FieldMask{Paths: []string{"does_not_exist"}}, opt)
			return err
		}()
		if !errors.Is(unknownErr, fields.ErrUnknownField) {
			t.Fatalf("unknown error = %v, want ErrUnknownField", unknownErr)
		}
		if info, ok := aipstatus.DetailAs[aipstatus.ErrorInfo](unknownErr); !ok || info.Domain != "library.example.com" {
			t.Errorf("unknown ErrorInfo = (%+v, %v)", info, ok)
		}
		if br, ok := aipstatus.DetailAs[aipstatus.BadRequest](unknownErr); !ok || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != "update_mask" {
			t.Errorf("unknown BadRequest = (%+v, %v)", br, ok)
		}
	})

	t.Run("modes_presence_immutable_required_and_allow_missing", func(t *testing.T) {
		ex := makeExisting()

		upOmitted := dynamicpb.NewMessage(bookMD)
		upOmitted.Set(bookMD.Fields().ByName("optional_rating"), protoreflect.ValueOfInt32(0))
		setStr(upOmitted, "url", "https://example.com")
		plan, err := ResolveUpdate(schema, ex, upOmitted, nil)
		if err != nil {
			t.Fatalf("ResolveUpdate(omitted) error = %v", err)
		}
		if plan.Mode() != fields.UpdateModeOmitted {
			t.Fatalf("Mode = %v, want OMITTED", plan.Mode())
		}
		if diff := cmp.Diff([]string{"url", "optional_rating"}, planPathStrings(plan)); diff != "" {
			t.Errorf("omitted paths mismatch (-want +got):\n%s", diff)
		}

		upChangedImm := makeExisting()
		setStr(upChangedImm, "immutable_code", "CHANGED")
		if _, err := ResolveUpdate(schema, ex, upChangedImm, &fieldmaskpb.FieldMask{Paths: []string{"immutable_code"}}); !errors.Is(err, fields.ErrImmutableField) {
			t.Fatalf("immutable change error = %v, want ErrImmutableField", err)
		}
		if _, err := ResolveUpdate(schema, nil, upChangedImm, &fieldmaskpb.FieldMask{Paths: []string{"title", "immutable_code"}}, UpdateOptions{SkipImmutableCheck: true}); err != nil {
			t.Fatalf("SkipImmutableCheck with nil existing error = %v", err)
		}

		upEmptyTitle := makeExisting()
		upEmptyTitle.Clear(bookMD.Fields().ByName("title"))
		if _, err := ResolveUpdate(schema, ex, upEmptyTitle, &fieldmaskpb.FieldMask{Paths: []string{"title"}}); !errors.Is(err, fields.ErrRequiredFieldMissing) {
			t.Fatalf("clearing required title error = %v, want ErrRequiredFieldMissing", err)
		}
		if _, err := ResolveUpdate(schema, nil, upEmptyTitle, &fieldmaskpb.FieldMask{Paths: []string{"invalid..mask"}}, UpdateOptions{AllowMissingCreate: true}); !errors.Is(err, fields.ErrRequiredFieldMissing) {
			t.Fatalf("AllowMissingCreate missing required title = %v, want ErrRequiredFieldMissing", err)
		}

		upCreate := dynamicpb.NewMessage(bookMD)
		setStr(upCreate, "name", "publishers/1/books/9")
		setStr(upCreate, "title", "New Book")
		setStr(upCreate, "immutable_code", "NEW-CODE")
		createPlan, err := ResolveUpdate(schema, nil, upCreate, &fieldmaskpb.FieldMask{Paths: []string{"bad..mask", "tags.0"}}, UpdateOptions{AllowMissingCreate: true})
		if err != nil {
			t.Fatalf("AllowMissingCreate should ignore pbMask, got error = %v", err)
		}
		if createPlan.Mode() != fields.UpdateModeCreate {
			t.Errorf("Mode = %v, want CREATE", createPlan.Mode())
		}

		noopPlan, err := ResolveUpdate(schema, ex, upEmptyTitle, &fieldmaskpb.FieldMask{})
		if err != nil {
			t.Fatalf("ResolveUpdate(empty mask) error = %v", err)
		}
		if !noopPlan.IsNoOp() {
			t.Errorf("expected IsNoOp() for empty mask")
		}

		mapPlan, err := ResolveUpdate(schema, ex, makeExisting(), &fieldmaskpb.FieldMask{Paths: []string{"labels.env"}}, UpdateOptions{AllowMapKeys: true})
		if err != nil {
			t.Fatalf("ResolveUpdate(AllowMapKeys) error = %v", err)
		}
		if diff := cmp.Diff([]string{"labels.env"}, planPathStrings(mapPlan)); diff != "" {
			t.Errorf("map paths mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestApplyUpdate(t *testing.T) {
	bookMD, otherMD := buildBookTestDescriptor(t)
	authorMD := bookMD.ParentFile().Messages().ByName("Author")
	schema := MustFieldSchema(bookMD)

	makeExisting := func() *dynamicpb.Message {
		b := dynamicpb.NewMessage(bookMD)
		setStr(b, "name", "publishers/1/books/1")
		setStr(b, "title", "Dune")
		setStr(b, "immutable_code", "ORIG")
		setStr(b, "create_time_str", "2026-01-01T00:00:00Z")
		setStr(b, "isbn", "978-0")
		b.Set(bookMD.Fields().ByName("optional_rating"), protoreflect.ValueOfInt32(5))
		a := dynamicpb.NewMessage(authorMD)
		setStr(a, "given_name", "Frank")
		setStr(a, "family_name", "Herbert")
		setStr(a, "created_by", "sys")
		b.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(a))
		b.Mutable(bookMD.Fields().ByName("labels")).Map().Set(
			protoreflect.ValueOfString("env").MapKey(),
			protoreflect.ValueOfString("prod"),
		)
		return b
	}

	t.Run("nil_and_mismatch_guards", func(t *testing.T) {
		var typedNil *dynamicpb.Message
		ex := makeExisting()
		other := dynamicpb.NewMessage(otherMD)
		if _, err := ApplyUpdate(nil, ex, ex, nil); !errors.Is(err, fields.ErrInvalidSchema) {
			t.Errorf("ApplyUpdate(nil schema) = %v, want fields.ErrInvalidSchema", err)
		}
		if _, err := ApplyUpdate(schema, nil, ex, nil, UpdateOptions{AllowMissingCreate: true}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("ApplyUpdate(nil dst) = %v, want ErrInvalidOption", err)
		}
		if _, err := ApplyUpdate(schema, typedNil, ex, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("ApplyUpdate(typed nil dst) = %v, want ErrInvalidOption", err)
		}
		if _, err := ApplyUpdate(schema, ex, nil, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("ApplyUpdate(nil src) = %v, want ErrInvalidOption", err)
		}
		if _, err := ApplyUpdate(schema, ex, typedNil, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("ApplyUpdate(typed nil src) = %v, want ErrInvalidOption", err)
		}
		if _, err := ApplyUpdate(schema, ex, other, nil); !errors.Is(err, ErrMessageTypeMismatch) {
			t.Errorf("ApplyUpdate(mismatch) = %v, want ErrMessageTypeMismatch", err)
		}
	})

	t.Run("omitted_mask_presence_and_oneof_switch", func(t *testing.T) {
		dst := makeExisting()
		src := dynamicpb.NewMessage(bookMD)
		setStr(src, "url", "https://example.com/dune")
		src.Set(bookMD.Fields().ByName("optional_rating"), protoreflect.ValueOfInt32(0))

		plan, err := ApplyUpdate(schema, dst, src, nil)
		if err != nil {
			t.Fatalf("ApplyUpdate(omitted) error = %v", err)
		}
		if plan.Mode() != fields.UpdateModeOmitted {
			t.Errorf("Mode = %v, want OMITTED", plan.Mode())
		}
		if getStr(dst, "title") != "Dune" {
			t.Errorf("implicit empty src title clobbered dst.title = %q", getStr(dst, "title"))
		}
		if !hasField(dst, "optional_rating") || dst.Get(bookMD.Fields().ByName("optional_rating")).Int() != 0 {
			t.Errorf("explicit optional_rating=0 not applied: has=%v val=%d", hasField(dst, "optional_rating"), dst.Get(bookMD.Fields().ByName("optional_rating")).Int())
		}
		if getStr(dst, "url") != "https://example.com/dune" || hasField(dst, "isbn") {
			t.Errorf("oneof switch failed: url=%q hasIsbn=%v", getStr(dst, "url"), hasField(dst, "isbn"))
		}
	})

	t.Run("allow_missing_create_into_empty_dst", func(t *testing.T) {
		dst := dynamicpb.NewMessage(bookMD)
		setStr(dst, "create_time_str", "server-set")
		src := dynamicpb.NewMessage(bookMD)
		setStr(src, "name", "publishers/1/books/9")
		setStr(src, "title", "Dune Messiah")
		setStr(src, "immutable_code", "CODE-9")
		setStr(src, "create_time_str", "client-ignored")

		plan, err := ApplyUpdate(schema, dst, src, &fieldmaskpb.FieldMask{Paths: []string{"title"}}, UpdateOptions{AllowMissingCreate: true})
		if err != nil {
			t.Fatalf("ApplyUpdate(AllowMissingCreate) error = %v", err)
		}
		if plan.Mode() != fields.UpdateModeCreate {
			t.Errorf("Mode = %v, want CREATE", plan.Mode())
		}
		if getStr(dst, "name") != "publishers/1/books/9" || getStr(dst, "title") != "Dune Messiah" || getStr(dst, "immutable_code") != "CODE-9" {
			t.Errorf("create fields = (%q, %q, %q)", getStr(dst, "name"), getStr(dst, "title"), getStr(dst, "immutable_code"))
		}
		if getStr(dst, "create_time_str") != "server-set" {
			t.Errorf("output-only create_time_str overwritten: %q", getStr(dst, "create_time_str"))
		}
	})

	t.Run("atomic_on_validation_failure_and_self_aliasing", func(t *testing.T) {
		dst := makeExisting()
		before := proto.Clone(dst)

		srcBadImm := makeExisting()
		setStr(srcBadImm, "title", "Changed Title")
		setStr(srcBadImm, "immutable_code", "TAMPERED")
		if _, err := ApplyUpdate(schema, dst, srcBadImm, &fieldmaskpb.FieldMask{Paths: []string{"title", "immutable_code"}}); !errors.Is(err, fields.ErrImmutableField) {
			t.Fatalf("ApplyUpdate(immutable changed) = %v, want ErrImmutableField", err)
		}
		if !proto.Equal(dst, before) {
			t.Errorf("dst mutated after immutable validation failure")
		}

		srcBadReq := makeExisting()
		srcBadReq.Clear(bookMD.Fields().ByName("title"))
		setStr(srcBadReq, "url", "https://example.com")
		if _, err := ApplyUpdate(schema, dst, srcBadReq, &fieldmaskpb.FieldMask{Paths: []string{"url", "title"}}); !errors.Is(err, fields.ErrRequiredFieldMissing) {
			t.Fatalf("ApplyUpdate(required cleared) = %v, want ErrRequiredFieldMissing", err)
		}
		if !proto.Equal(dst, before) {
			t.Errorf("dst mutated after required validation failure")
		}

		plan, err := ApplyUpdate(schema, dst, dst, &fieldmaskpb.FieldMask{Paths: []string{"title"}})
		if err != nil {
			t.Fatalf("ApplyUpdate(self alias) error = %v", err)
		}
		if plan.Mode() != fields.UpdateModePartial || !proto.Equal(dst, before) {
			t.Errorf("self-aliasing altered dst or plan mode = %v", plan.Mode())
		}

		srcMap := dynamicpb.NewMessage(bookMD)
		srcMap.Mutable(bookMD.Fields().ByName("labels")).Map().Set(
			protoreflect.ValueOfString("env").MapKey(),
			protoreflect.ValueOfString("staging"),
		)
		mapPlan, err := ApplyUpdate(schema, dst, srcMap, &fieldmaskpb.FieldMask{Paths: []string{"labels.env"}}, UpdateOptions{AllowMapKeys: true})
		if err != nil {
			t.Fatalf("ApplyUpdate(AllowMapKeys) error = %v", err)
		}
		if mapPlan.Mode() != fields.UpdateModePartial {
			t.Errorf("mapPlan.Mode() = %v, want PARTIAL", mapPlan.Mode())
		}
		if got := dst.Get(bookMD.Fields().ByName("labels")).Map().Get(protoreflect.ValueOfString("env").MapKey()).String(); got != "staging" {
			t.Errorf("labels.env = %q, want staging", got)
		}
	})
}

func BenchmarkResolveUpdate(b *testing.B) {
	bookMD, _ := buildBookTestDescriptor(b)
	authorMD := bookMD.ParentFile().Messages().ByName("Author")
	schema := MustFieldSchema(bookMD)
	pbMask := &fieldmaskpb.FieldMask{Paths: []string{"title", "author.given_name", "tags"}}

	existing := dynamicpb.NewMessage(bookMD)
	setStr(existing, "name", "publishers/1/books/1")
	setStr(existing, "title", "Old")
	setStr(existing, "immutable_code", "ORIG")
	exAuthor := dynamicpb.NewMessage(authorMD)
	setStr(exAuthor, "given_name", "Alice")
	setStr(exAuthor, "family_name", "Smith")
	existing.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(exAuthor))

	updated := dynamicpb.NewMessage(bookMD)
	setStr(updated, "title", "New")
	upAuthor := dynamicpb.NewMessage(authorMD)
	setStr(upAuthor, "given_name", "Alicia")
	updated.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(upAuthor))
	updated.Mutable(bookMD.Fields().ByName("tags")).List().Append(protoreflect.ValueOfString("sci-fi"))

	b.ReportAllocs()
	for b.Loop() {
		plan, err := ResolveUpdate(schema, existing, updated, pbMask)
		if err != nil || plan == nil {
			b.Fatalf("ResolveUpdate() = (%v, %v)", plan, err)
		}
	}
}

func BenchmarkApplyUpdate(b *testing.B) {
	bookMD, _ := buildBookTestDescriptor(b)
	authorMD := bookMD.ParentFile().Messages().ByName("Author")
	schema := MustFieldSchema(bookMD)
	pbMask := &fieldmaskpb.FieldMask{Paths: []string{"title", "author.given_name", "tags"}}

	dst := dynamicpb.NewMessage(bookMD)
	setStr(dst, "name", "publishers/1/books/1")
	setStr(dst, "title", "Old")
	setStr(dst, "immutable_code", "ORIG")
	dstAuthor := dynamicpb.NewMessage(authorMD)
	setStr(dstAuthor, "given_name", "Alice")
	setStr(dstAuthor, "family_name", "Smith")
	dst.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(dstAuthor))

	src := dynamicpb.NewMessage(bookMD)
	setStr(src, "title", "New")
	srcAuthor := dynamicpb.NewMessage(authorMD)
	setStr(srcAuthor, "given_name", "Alicia")
	src.Set(bookMD.Fields().ByName("author"), protoreflect.ValueOfMessage(srcAuthor))
	src.Mutable(bookMD.Fields().ByName("tags")).List().Append(protoreflect.ValueOfString("sci-fi"))

	b.ReportAllocs()
	for b.Loop() {
		plan, err := ApplyUpdate(schema, dst, src, pbMask)
		if err != nil || plan == nil {
			b.Fatalf("ApplyUpdate() = (%v, %v)", plan, err)
		}
	}
}
