// Package aipconnect adapts Connect RPC v2 servers and clients to the
// transport-agnostic core packages and protobuf converters in golang-aip.
//
// It provides bidirectional conversion between [*aipstatus.Error] and
// [*connect.Error] with protobuf error details compatible with Connect,
// gRPC, gRPC-Web, and Vanguard transcoding; side-channel partial-response
// field mask extraction and header helpers; Accept-Language extraction,
// locale negotiation backed by [codes], and header helpers; and a composable
// [connect.ServerInterceptor] covering unary and streaming RPCs that attaches
// extracted request state via [fields.WithMask] and [codes.WithLanguage].
//
// By default, [ToError] and [NewServerInterceptor] never pass remote
// [*connect.Error] values through as client-facing errors (even when their
// local cause wraps [context.Canceled] or [context.DeadlineExceeded]), mapping
// them to safe generic internal errors while retaining the original error in
// the local cause chain.
//
// Functions accepting variadic options structs take zero or one struct value
// and enforce default rules on the zero value; passing more than one struct
// fails with [ErrInvalidOption]. All configured interceptors are immutable
// after construction and safe for concurrent use. Configuration and
// nil-argument errors return plain errors wrapping [ErrInvalidOption]; request
// header validation failures return structured [*aipstatus.Error] values whose
// causes match the exported Err* sentinels (or core [fields] and [codes]
// sentinels) via [errors.Is].
package aipconnect
