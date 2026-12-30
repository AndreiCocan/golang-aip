// Package aiphttp adapts Go standard library [net/http] servers and clients to
// the transport-agnostic core packages in golang-aip without external runtime
// dependencies.
//
// It provides HTTP/1.1+JSON error marshaling, unmarshaling, and response
// writing for [aipstatus.Error]; RFC 7232/9110 conditional entity-tag header
// parsing, evaluation, and response helpers; side-channel partial-response
// field mask extraction; HTTP Accept-Language extraction and locale
// negotiation backed by [codes]; standard method query parameter parsing with
// camelCase and snake_case support; and composable [net/http] middleware and
// error-returning handler adapters that attach extracted request state via
// [fields.WithMask] and [codes.WithLanguage].
//
// Functions accepting variadic options structs take zero or one struct value
// and enforce default rules on the zero value; passing more than one struct
// fails with [ErrInvalidOption]. All configured middleware and handlers are
// immutable after construction and safe for concurrent use. Configuration and
// nil-argument errors return plain errors wrapping [ErrInvalidOption]; client
// request validation failures return structured [*aipstatus.Error] values
// whose causes match the exported Err* sentinels (or core [fields], [etag],
// and [codes] sentinels) via [errors.Is].
package aiphttp
