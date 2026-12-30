package aipproto

import (
	"errors"
	"testing"

	"cloud.google.com/go/longrunning/autogen/longrunningpb"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/lro"
)

func TestToAndFromOperation(t *testing.T) {
	metaPayload, err := MarshalPayload(wrapperspb.String("progress-50"))
	if err != nil {
		t.Fatalf("MarshalPayload(meta) error = %v", err)
	}
	respPayload, err := MarshalPayload(wrapperspb.Int64(42))
	if err != nil {
		t.Fatalf("MarshalPayload(resp) error = %v", err)
	}
	statusErr := aipstatus.MustNew(
		aipstatus.CodeAborted,
		"Operation was aborted.",
		aipstatus.ErrorInfo{Reason: "OP_ABORTED", Domain: "library.googleapis.com"},
	)

	cases := []struct {
		name string
		op   lro.Operation
	}{
		{
			name: "pending_with_metadata",
			op: lro.Operation{
				Name:     "publishers/1/operations/op-1",
				Metadata: metaPayload,
				Done:     false,
			},
		},
		{
			name: "completed_success",
			op: lro.Operation{
				Name:     "operations/op-2",
				Metadata: metaPayload,
				Done:     true,
				Response: respPayload,
			},
		},
		{
			name: "validate_only_preview_empty_name",
			op: lro.Operation{
				Done:     true,
				Response: lro.EmptyPayload(),
			},
		},
		{
			name: "completed_error",
			op: lro.Operation{
				Name:  "operations/op-3",
				Done:  true,
				Error: statusErr,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pbOp, err := ToOperation(tc.op)
			if err != nil {
				t.Fatalf("ToOperation() error = %v", err)
			}
			got, err := FromOperation(pbOp)
			if err != nil {
				t.Fatalf("FromOperation() error = %v", err)
			}
			if got.Name != tc.op.Name || got.Done != tc.op.Done {
				t.Errorf("Name/Done = (%q, %v), want (%q, %v)", got.Name, got.Done, tc.op.Name, tc.op.Done)
			}
			if !got.Metadata.Equal(tc.op.Metadata) {
				t.Errorf("Metadata mismatch")
			}
			if !got.Response.Equal(tc.op.Response) {
				t.Errorf("Response mismatch")
			}
			if (got.Error == nil) != (tc.op.Error == nil) {
				t.Fatalf("Error presence mismatch: got %v, want %v", got.Error, tc.op.Error)
			}
			if got.Error != nil && !errors.Is(got.Error, tc.op.Error) {
				t.Errorf("Error = %v, want %v", got.Error, tc.op.Error)
			}
		})
	}

	t.Run("invalid_operations", func(t *testing.T) {
		if _, err := ToOperation(lro.Operation{Done: true}); !errors.Is(err, ErrInvalidOperation) {
			t.Errorf("ToOperation(done without result) = %v, want ErrInvalidOperation", err)
		}
		if _, err := FromOperation(nil); !errors.Is(err, ErrInvalidOperation) {
			t.Errorf("FromOperation(nil) = %v, want ErrInvalidOperation", err)
		}
		if _, err := FromOperation(&longrunningpb.Operation{Name: "operations/1", Done: true}); !errors.Is(err, ErrInvalidOperation) {
			t.Errorf("FromOperation(done without result) = %v, want ErrInvalidOperation", err)
		}
		if _, err := FromOperation(&longrunningpb.Operation{
			Name:   "operations/1",
			Done:   true,
			Result: &longrunningpb.Operation_Response{Response: nil},
		}); !errors.Is(err, ErrInvalidOperation) {
			t.Errorf("FromOperation(nil response) = %v, want ErrInvalidOperation", err)
		}
		if _, err := FromOperation(&longrunningpb.Operation{
			Name:   "operations/1",
			Done:   true,
			Result: &longrunningpb.Operation_Error{Error: nil},
		}); !errors.Is(err, ErrInvalidOperation) {
			t.Errorf("FromOperation(nil error) = %v, want ErrInvalidOperation", err)
		}
		unknownDetail, _ := anypb.New(wrapperspb.String("x"))
		infoDetail, _ := anypb.New(&errdetails.ErrorInfo{Reason: "OP_FAIL", Domain: "example.com"})
		pbWithUnknown := &longrunningpb.Operation{
			Name: "operations/1",
			Done: true,
			Result: &longrunningpb.Operation_Error{
				Error: &statuspb.Status{
					Code:    int32(aipstatus.CodeInternal),
					Message: "failed",
					Details: []*anypb.Any{infoDetail, unknownDetail},
				},
			},
		}
		if _, err := FromOperation(pbWithUnknown); !errors.Is(err, ErrUnsupportedDetail) {
			t.Errorf("FromOperation(unknown detail) = %v, want ErrUnsupportedDetail", err)
		}
		if _, err := FromOperation(pbWithUnknown, StatusOptions{IgnoreUnknownDetails: true}); err != nil {
			t.Errorf("FromOperation(StatusOptions{IgnoreUnknownDetails: true}) error = %v", err)
		}
	})
}

func TestMarshalAndUnmarshalPayload(t *testing.T) {
	in := wrapperspb.String("hello world")
	p, err := MarshalPayload(in)
	if err != nil {
		t.Fatalf("MarshalPayload() error = %v", err)
	}
	if p.TypeURL != "type.googleapis.com/google.protobuf.StringValue" {
		t.Fatalf("TypeURL = %q", p.TypeURL)
	}

	var out wrapperspb.StringValue
	if err := UnmarshalPayload(p, &out); err != nil {
		t.Fatalf("UnmarshalPayload() error = %v", err)
	}
	if out.GetValue() != "hello world" {
		t.Errorf("Value = %q, want hello world", out.GetValue())
	}

	if _, err := MarshalPayload(nil); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("MarshalPayload(nil) = %v, want ErrInvalidPayload", err)
	}
	if err := UnmarshalPayload(nil, &out); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("UnmarshalPayload(nil payload) = %v, want ErrInvalidPayload", err)
	}
	if err := UnmarshalPayload(p, nil); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("UnmarshalPayload(nil dst) = %v, want ErrInvalidPayload", err)
	}
	if err := UnmarshalPayload(p, &emptypb.Empty{}); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("UnmarshalPayload(wrong dst type) = %v, want ErrInvalidPayload", err)
	}
	if err := UnmarshalPayload(&lro.Payload{TypeURL: "bad-url"}, &out); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("UnmarshalPayload(bad type URL) = %v, want ErrInvalidPayload", err)
	}
	if err := UnmarshalPayload(&lro.Payload{TypeURL: p.TypeURL, Data: []byte{0xff, 0xff}}, &out); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("UnmarshalPayload(corrupt bytes) = %v, want ErrInvalidPayload", err)
	}
}

func TestExtractOperationInfo(t *testing.T) {
	files := new(protoregistry.Files)
	resolver := chainedResolver{local: files}

	importedFDP := &descriptorpb.FileDescriptorProto{
		Name:    new("test/common_lro.proto"),
		Package: new("common.v1"),
		Syntax:  new("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{Name: new("SharedMetadata")},
		},
	}
	importedFD, err := protodesc.NewFile(importedFDP, resolver)
	if err != nil {
		t.Fatalf("NewFile(common_lro) error = %v", err)
	}
	if err := files.RegisterFile(importedFD); err != nil {
		t.Fatalf("RegisterFile(common_lro) error = %v", err)
	}

	opInfoOpts := func(resp, meta string) *descriptorpb.MethodOptions {
		o := &descriptorpb.MethodOptions{}
		proto.SetExtension(o, longrunningpb.E_OperationInfo, &longrunningpb.OperationInfo{
			ResponseType: resp,
			MetadataType: meta,
		})
		return o
	}

	svcFDP := &descriptorpb.FileDescriptorProto{
		Name:    new("test/svc_lro.proto"),
		Package: new("library.v1"),
		Syntax:  new("proto3"),
		Dependency: []string{
			"google/longrunning/operations.proto",
			"google/protobuf/empty.proto",
			"test/common_lro.proto",
		},
		MessageType: []*descriptorpb.DescriptorProto{
			{Name: new("Req")},
			{
				Name: new("Book"),
				NestedType: []*descriptorpb.DescriptorProto{
					{Name: new("NestedMeta")},
				},
			},
			{Name: new("OpMetadata")},
		},
		Service: []*descriptorpb.ServiceDescriptorProto{
			{
				Name: new("Library"),
				Method: []*descriptorpb.MethodDescriptorProto{
					{
						Name:       new("GetBook"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".library.v1.Book"),
					},
					{
						Name:       new("CreateBook"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".google.longrunning.Operation"),
						Options:    opInfoOpts("Book", "OpMetadata"),
					},
					{
						Name:       new("NestedMetaOp"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".google.longrunning.Operation"),
						Options:    opInfoOpts("Book", "Book.NestedMeta"),
					},
					{
						Name:       new("DeleteBook"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".google.longrunning.Operation"),
						Options:    opInfoOpts("google.protobuf.Empty", "common.v1.SharedMetadata"),
					},
					{
						Name:       new("MissingAnnotation"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".google.longrunning.Operation"),
					},
					{
						Name:       new("WrongOutput"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".library.v1.Book"),
						Options:    opInfoOpts("Book", "OpMetadata"),
					},
					{
						Name:            new("ServerStream"),
						InputType:       new(".library.v1.Req"),
						OutputType:      new(".google.longrunning.Operation"),
						ServerStreaming: new(true),
						Options:         opInfoOpts("Book", "OpMetadata"),
					},
					{
						Name:            new("ClientStream"),
						InputType:       new(".library.v1.Req"),
						OutputType:      new(".google.longrunning.Operation"),
						ClientStreaming: new(true),
						Options:         opInfoOpts("Book", "OpMetadata"),
					},
					{
						Name:       new("MissingMetadata"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".google.longrunning.Operation"),
						Options:    opInfoOpts("Book", ""),
					},
					{
						Name:       new("MissingResponse"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".google.longrunning.Operation"),
						Options:    opInfoOpts("", "OpMetadata"),
					},
					{
						Name:       new("UnqualifiedOtherPkg"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".google.longrunning.Operation"),
						Options:    opInfoOpts("Book", "SharedMetadata"),
					},
					{
						Name:       new("UnknownType"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".google.longrunning.Operation"),
						Options:    opInfoOpts("library.v1.DoesNotExist", "OpMetadata"),
					},
					{
						Name:       new("UnimportedGlobalType"),
						InputType:  new(".library.v1.Req"),
						OutputType: new(".google.longrunning.Operation"),
						Options:    opInfoOpts("google.protobuf.StringValue", "OpMetadata"),
					},
				},
			},
		},
	}

	svcFD, err := protodesc.NewFile(svcFDP, resolver)
	if err != nil {
		t.Fatalf("NewFile(svc_lro) error = %v", err)
	}
	svc := svcFD.Services().ByName("Library")

	if info, ok, err := ExtractOperationInfo(svc.Methods().ByName("GetBook")); err != nil || ok || info.ResponseType != "" {
		t.Fatalf("GetBook = (%+v, %v, %v), want zero/false/nil", info, ok, err)
	}

	createInfo, ok, err := ExtractOperationInfo(svc.Methods().ByName("CreateBook"))
	if err != nil || !ok {
		t.Fatalf("CreateBook = (%+v, %v, %v)", createInfo, ok, err)
	}
	if diff := cmp.Diff(
		[2]string{"library.v1.Book", "library.v1.OpMetadata"},
		[2]string{createInfo.ResponseType, createInfo.MetadataType},
	); diff != "" {
		t.Errorf("CreateBook types mismatch (-want +got):\n%s", diff)
	}
	if createInfo.ResponseDescriptor == nil || createInfo.MetadataDescriptor == nil {
		t.Errorf("CreateBook descriptors should be non-nil")
	}

	deleteInfo, ok, err := ExtractOperationInfo(svc.Methods().ByName("DeleteBook"))
	if err != nil || !ok {
		t.Fatalf("DeleteBook = (%+v, %v, %v)", deleteInfo, ok, err)
	}
	if deleteInfo.ResponseType != "google.protobuf.Empty" || deleteInfo.MetadataType != "common.v1.SharedMetadata" {
		t.Errorf("DeleteBook = (%q, %q)", deleteInfo.ResponseType, deleteInfo.MetadataType)
	}

	nestedInfo, ok, err := ExtractOperationInfo(svc.Methods().ByName("NestedMetaOp"))
	if err != nil || !ok {
		t.Fatalf("NestedMetaOp = (%+v, %v, %v)", nestedInfo, ok, err)
	}
	if nestedInfo.MetadataType != "library.v1.Book.NestedMeta" {
		t.Errorf("NestedMetaOp MetadataType = %q, want library.v1.Book.NestedMeta", nestedInfo.MetadataType)
	}

	errMethods := []string{
		"MissingAnnotation",
		"WrongOutput",
		"ServerStream",
		"ClientStream",
		"MissingMetadata",
		"MissingResponse",
		"UnqualifiedOtherPkg",
		"UnknownType",
		"UnimportedGlobalType",
	}
	for _, m := range errMethods {
		if _, _, err := ExtractOperationInfo(svc.Methods().ByName(protoreflect.Name(m))); !errors.Is(err, ErrInvalidOperationInfo) {
			t.Errorf("ExtractOperationInfo(%s) = %v, want ErrInvalidOperationInfo", m, err)
		}
	}
	if _, _, err := ExtractOperationInfo(nil); !errors.Is(err, ErrInvalidOperationInfo) {
		t.Errorf("ExtractOperationInfo(nil) = %v, want ErrInvalidOperationInfo", err)
	}
}

func BenchmarkToOperation(b *testing.B) {
	resp, err := MarshalPayload(wrapperspb.String("done"))
	if err != nil {
		b.Fatalf("MarshalPayload() error = %v", err)
	}
	op := lro.Operation{
		Name:     "publishers/1/operations/op-1",
		Metadata: lro.EmptyPayload(),
		Done:     true,
		Response: resp,
	}
	b.ReportAllocs()
	for b.Loop() {
		pb, err := ToOperation(op)
		if err != nil || pb == nil {
			b.Fatalf("ToOperation() = (%v, %v)", pb, err)
		}
	}
}

func BenchmarkFromOperation(b *testing.B) {
	resp, err := MarshalPayload(wrapperspb.String("done"))
	if err != nil {
		b.Fatalf("MarshalPayload() error = %v", err)
	}
	pb, err := ToOperation(lro.Operation{
		Name:     "publishers/1/operations/op-1",
		Metadata: lro.EmptyPayload(),
		Done:     true,
		Response: resp,
	})
	if err != nil {
		b.Fatalf("ToOperation() error = %v", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		op, err := FromOperation(pb)
		if err != nil || !op.Done {
			b.Fatalf("FromOperation() = (%+v, %v)", op, err)
		}
	}
}
