package aipproto

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"cloud.google.com/go/longrunning/autogen/longrunningpb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/AndreiCocan/golang-aip/lro"
)

const (
	typeURLPrefix            = "type.googleapis.com/"
	longrunningOperationName = protoreflect.FullName("google.longrunning.Operation")
)

var (
	// ErrInvalidOperation reports that an [lro.Operation] or google.longrunning.Operation violates operation invariants.
	ErrInvalidOperation = errors.New("aipproto: invalid operation")
	// ErrInvalidPayload reports that a message or [lro.Payload] is nil, mismatched in type, or cannot be marshaled or unmarshaled.
	ErrInvalidPayload = errors.New("aipproto: invalid payload")
	// ErrInvalidOperationInfo reports that a method's google.longrunning.operation_info annotation or signature is invalid.
	ErrInvalidOperationInfo = errors.New("aipproto: invalid operation info")
)

// OperationInfo describes the resolved response and metadata message types
// declared by a google.longrunning.operation_info method annotation.
type OperationInfo struct {
	ResponseType       string
	MetadataType       string
	ResponseDescriptor protoreflect.MessageDescriptor
	MetadataDescriptor protoreflect.MessageDescriptor
}

// ToOperation validates op and converts it into a google.longrunning.Operation
// protobuf message with defensively cloned payload byte slices.
//
// Invalid operations wrap [ErrInvalidOperation].
func ToOperation(op lro.Operation) (*longrunningpb.Operation, error) {
	if err := op.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidOperation, err)
	}
	pb := &longrunningpb.Operation{
		Name: op.Name,
		Done: op.Done,
	}
	if op.Metadata != nil {
		pb.Metadata = &anypb.Any{
			TypeUrl: op.Metadata.TypeURL,
			Value:   slices.Clone(op.Metadata.Data),
		}
	}
	if op.Done {
		if op.Response != nil {
			pb.Result = &longrunningpb.Operation_Response{
				Response: &anypb.Any{
					TypeUrl: op.Response.TypeURL,
					Value:   slices.Clone(op.Response.Data),
				},
			}
		} else if op.Error != nil {
			st, err := ToStatus(op.Error)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrInvalidOperation, err)
			}
			pb.Result = &longrunningpb.Operation_Error{
				Error: st,
			}
		}
	}
	return pb, nil
}

// FromOperation converts and validates a google.longrunning.Operation protobuf
// message into an [lro.Operation], forwarding opts to [FromStatus] when decoding
// an error status.
//
// Nil or invalid operations return an error wrapping [ErrInvalidOperation].
func FromOperation(pb *longrunningpb.Operation, opts ...StatusOptions) (lro.Operation, error) {
	if pb == nil {
		return lro.Operation{}, fmt.Errorf("%w: operation must not be nil", ErrInvalidOperation)
	}
	op := lro.Operation{
		Name: pb.GetName(),
		Done: pb.GetDone(),
	}
	if meta := pb.GetMetadata(); meta != nil {
		op.Metadata = &lro.Payload{
			TypeURL: meta.GetTypeUrl(),
			Data:    slices.Clone(meta.GetValue()),
		}
	}
	switch res := pb.GetResult().(type) {
	case *longrunningpb.Operation_Response:
		if res.Response == nil {
			return lro.Operation{}, fmt.Errorf("%w: operation response must not be nil", ErrInvalidOperation)
		}
		op.Response = &lro.Payload{
			TypeURL: res.Response.GetTypeUrl(),
			Data:    slices.Clone(res.Response.GetValue()),
		}
	case *longrunningpb.Operation_Error:
		if res.Error == nil {
			return lro.Operation{}, fmt.Errorf("%w: operation error must not be nil", ErrInvalidOperation)
		}
		statusErr, err := FromStatus(res.Error, opts...)
		if err != nil {
			return lro.Operation{}, fmt.Errorf("%w: %w", ErrInvalidOperation, err)
		}
		op.Error = statusErr
	case nil:
	default:
		return lro.Operation{}, fmt.Errorf("%w: unsupported operation result %T", ErrInvalidOperation, res)
	}
	if err := op.Validate(); err != nil {
		return lro.Operation{}, fmt.Errorf("%w: %w", ErrInvalidOperation, err)
	}
	return op, nil
}

// MarshalPayload serializes msg into an [lro.Payload] with the canonical
// type.googleapis.com/{full_name} type URL.
//
// Nil, invalid, or unmarshalable messages wrap [ErrInvalidPayload].
func MarshalPayload(msg proto.Message) (*lro.Payload, error) {
	if !isValidProtoMessage(msg) {
		return nil, fmt.Errorf("%w: message must not be nil", ErrInvalidPayload)
	}
	fullName := msg.ProtoReflect().Descriptor().FullName()
	if fullName == "" {
		return nil, fmt.Errorf("%w: message descriptor has empty full name", ErrInvalidPayload)
	}
	data, err := proto.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal %s: %w", ErrInvalidPayload, fullName, err)
	}
	return &lro.Payload{
		TypeURL: typeURLPrefix + string(fullName),
		Data:    data,
	}, nil
}

// UnmarshalPayload validates p, verifies that its type URL message name matches
// dst's descriptor full name, and unmarshals its bytes into dst.
//
// Nil arguments, invalid payloads, type mismatches, and decode errors wrap
// [ErrInvalidPayload].
func UnmarshalPayload(p *lro.Payload, dst proto.Message) error {
	if p == nil {
		return fmt.Errorf("%w: payload must not be nil", ErrInvalidPayload)
	}
	if err := p.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidPayload, err)
	}
	if !isValidProtoMessage(dst) {
		return fmt.Errorf("%w: destination message must not be nil", ErrInvalidPayload)
	}
	msgName, ok := extractTypeURLMessageName(p.TypeURL)
	if !ok {
		return fmt.Errorf("%w: invalid payload type URL %q", ErrInvalidPayload, p.TypeURL)
	}
	wantName := string(dst.ProtoReflect().Descriptor().FullName())
	if msgName != wantName {
		return fmt.Errorf("%w: payload type %q does not match destination %q", ErrInvalidPayload, msgName, wantName)
	}
	if err := proto.Unmarshal(p.Data, dst); err != nil {
		return fmt.Errorf("%w: unmarshal %s: %w", ErrInvalidPayload, wantName, err)
	}
	return nil
}

// ExtractOperationInfo extracts and validates the google.longrunning.operation_info
// annotation on md, resolving both response_type and metadata_type against md's
// defining file and transitive imports.
//
// Methods that neither return google.longrunning.Operation nor carry
// operation_info return (zero, false, nil). Streaming methods, mismatched return
// types, missing annotations, empty type names, and unresolved message types
// return an error wrapping [ErrInvalidOperationInfo].
func ExtractOperationInfo(md protoreflect.MethodDescriptor) (OperationInfo, bool, error) {
	if md == nil {
		return OperationInfo{}, false, fmt.Errorf("%w: method descriptor must not be nil", ErrInvalidOperationInfo)
	}
	mdOpts := md.Options()
	hasExt := mdOpts != nil && proto.HasExtension(mdOpts, longrunningpb.E_OperationInfo)
	returnsOp := md.Output() != nil && md.Output().FullName() == longrunningOperationName

	if !hasExt && !returnsOp {
		return OperationInfo{}, false, nil
	}
	if !hasExt {
		return OperationInfo{}, false, fmt.Errorf("%w: method %s returns %s without google.longrunning.operation_info", ErrInvalidOperationInfo, md.FullName(), longrunningOperationName)
	}
	if !returnsOp {
		outName := "<nil>"
		if md.Output() != nil {
			outName = string(md.Output().FullName())
		}
		return OperationInfo{}, false, fmt.Errorf("%w: method %s has operation_info but returns %s instead of %s", ErrInvalidOperationInfo, md.FullName(), outName, longrunningOperationName)
	}
	if md.IsStreamingClient() || md.IsStreamingServer() {
		return OperationInfo{}, false, fmt.Errorf("%w: method %s must be unary (non-streaming)", ErrInvalidOperationInfo, md.FullName())
	}

	oi, ok := proto.GetExtension(mdOpts, longrunningpb.E_OperationInfo).(*longrunningpb.OperationInfo)
	if !ok || oi == nil {
		return OperationInfo{}, false, fmt.Errorf("%w: method %s has nil operation_info", ErrInvalidOperationInfo, md.FullName())
	}
	rawResp := oi.GetResponseType()
	if rawResp == "" {
		return OperationInfo{}, false, fmt.Errorf("%w: method %s operation_info missing response_type", ErrInvalidOperationInfo, md.FullName())
	}
	rawMeta := oi.GetMetadataType()
	if rawMeta == "" {
		return OperationInfo{}, false, fmt.Errorf("%w: method %s operation_info missing metadata_type", ErrInvalidOperationInfo, md.FullName())
	}

	file := md.ParentFile()
	respMD, err := resolveOperationMessageType(file, rawResp)
	if err != nil {
		return OperationInfo{}, false, fmt.Errorf("%w: method %s response_type: %w", ErrInvalidOperationInfo, md.FullName(), err)
	}
	metaMD, err := resolveOperationMessageType(file, rawMeta)
	if err != nil {
		return OperationInfo{}, false, fmt.Errorf("%w: method %s metadata_type: %w", ErrInvalidOperationInfo, md.FullName(), err)
	}

	return OperationInfo{
		ResponseType:       string(respMD.FullName()),
		MetadataType:       string(metaMD.FullName()),
		ResponseDescriptor: respMD,
		MetadataDescriptor: metaMD,
	}, true, nil
}

func resolveOperationMessageType(file protoreflect.FileDescriptor, rawName string) (protoreflect.MessageDescriptor, error) {
	if !isValidProtoTypeName(rawName) {
		return nil, fmt.Errorf("invalid message type name %q", rawName)
	}

	var pkg protoreflect.FullName
	if file != nil {
		pkg = file.Package()
	}
	hasDot := strings.ContainsRune(rawName, '.')

	if hasDot {
		fullName := protoreflect.FullName(rawName)
		if md, ok := findMessageInFileTree(file, fullName); ok {
			return md, nil
		}
		if pkg != "" {
			pkgQualified := protoreflect.FullName(string(pkg) + "." + rawName)
			if md, ok := findMessageInFileTree(file, pkgQualified); ok {
				return md, nil
			}
		}
		return nil, fmt.Errorf("message %q not found", rawName)
	}

	fullName := protoreflect.FullName(rawName)
	if pkg != "" {
		fullName = protoreflect.FullName(string(pkg) + "." + rawName)
	}
	if md, ok := findMessageInFileTree(file, fullName); ok {
		return md, nil
	}
	return nil, fmt.Errorf("message %q not found in package %q", rawName, pkg)
}

func findMessageInFileTree(root protoreflect.FileDescriptor, fullName protoreflect.FullName) (protoreflect.MessageDescriptor, bool) {
	visited := make(map[protoreflect.FileDescriptor]struct{}, 4)
	return searchFileTreeForMessage(root, fullName, visited)
}

func searchFileTreeForMessage(
	fd protoreflect.FileDescriptor,
	fullName protoreflect.FullName,
	visited map[protoreflect.FileDescriptor]struct{},
) (protoreflect.MessageDescriptor, bool) {
	if fd == nil {
		return nil, false
	}
	if _, seen := visited[fd]; seen {
		return nil, false
	}
	visited[fd] = struct{}{}

	if md, ok := searchMessagesByFullName(fd.Messages(), fullName); ok {
		return md, true
	}
	imports := fd.Imports()
	for i := range imports.Len() {
		if md, ok := searchFileTreeForMessage(imports.Get(i).FileDescriptor, fullName, visited); ok {
			return md, true
		}
	}
	return nil, false
}

func searchMessagesByFullName(msgs protoreflect.MessageDescriptors, fullName protoreflect.FullName) (protoreflect.MessageDescriptor, bool) {
	for i := range msgs.Len() {
		md := msgs.Get(i)
		if md.IsMapEntry() {
			continue
		}
		if md.FullName() == fullName {
			return md, true
		}
		if nested, ok := searchMessagesByFullName(md.Messages(), fullName); ok {
			return nested, true
		}
	}
	return nil, false
}

func isValidProtoTypeName(name string) bool {
	if name == "" || name[0] == '.' || name[len(name)-1] == '.' {
		return false
	}
	for seg := range strings.SplitSeq(name, ".") {
		if !isProtoIdentifier(seg) {
			return false
		}
	}
	return true
}
