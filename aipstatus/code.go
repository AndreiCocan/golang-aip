package aipstatus

import "strconv"

// Code represents a canonical RPC status code.
type Code int32

// Canonical status code values matching standard RPC status numbering.
const (
	// CodeOK indicates the operation completed without error.
	CodeOK Code = 0
	// CodeCancelled indicates the operation was cancelled, typically by the caller.
	CodeCancelled Code = 1
	// CodeUnknown indicates an unknown error or an error from another error space.
	CodeUnknown Code = 2
	// CodeInvalidArgument indicates the client specified an invalid argument.
	CodeInvalidArgument Code = 3
	// CodeDeadlineExceeded indicates the deadline expired before the operation completed.
	CodeDeadlineExceeded Code = 4
	// CodeNotFound indicates a requested entity was not found.
	CodeNotFound Code = 5
	// CodeAlreadyExists indicates the entity a client attempted to create already exists.
	CodeAlreadyExists Code = 6
	// CodePermissionDenied indicates the caller does not have permission to execute the operation.
	CodePermissionDenied Code = 7
	// CodeResourceExhausted indicates a resource or quota has been exhausted.
	CodeResourceExhausted Code = 8
	// CodeFailedPrecondition indicates the system is not in a state required for the operation.
	CodeFailedPrecondition Code = 9
	// CodeAborted indicates the operation was aborted, typically due to a concurrency conflict.
	CodeAborted Code = 10
	// CodeOutOfRange indicates the operation was attempted past the valid range.
	CodeOutOfRange Code = 11
	// CodeUnimplemented indicates the operation is not implemented or not supported.
	CodeUnimplemented Code = 12
	// CodeInternal indicates an internal server error.
	CodeInternal Code = 13
	// CodeUnavailable indicates the service is currently unavailable and the request may be retried.
	CodeUnavailable Code = 14
	// CodeDataLoss indicates unrecoverable data loss or corruption.
	CodeDataLoss Code = 15
	// CodeUnauthenticated indicates the request does not have valid authentication credentials.
	CodeUnauthenticated Code = 16
)

var codeNames = [17]string{
	CodeOK:                 "OK",
	CodeCancelled:          "CANCELLED",
	CodeUnknown:            "UNKNOWN",
	CodeInvalidArgument:    "INVALID_ARGUMENT",
	CodeDeadlineExceeded:   "DEADLINE_EXCEEDED",
	CodeNotFound:           "NOT_FOUND",
	CodeAlreadyExists:      "ALREADY_EXISTS",
	CodePermissionDenied:   "PERMISSION_DENIED",
	CodeResourceExhausted:  "RESOURCE_EXHAUSTED",
	CodeFailedPrecondition: "FAILED_PRECONDITION",
	CodeAborted:            "ABORTED",
	CodeOutOfRange:         "OUT_OF_RANGE",
	CodeUnimplemented:      "UNIMPLEMENTED",
	CodeInternal:           "INTERNAL",
	CodeUnavailable:        "UNAVAILABLE",
	CodeDataLoss:           "DATA_LOSS",
	CodeUnauthenticated:    "UNAUTHENTICATED",
}

var codeHTTPStatus = [17]int{
	CodeOK:                 200,
	CodeCancelled:          499,
	CodeUnknown:            500,
	CodeInvalidArgument:    400,
	CodeDeadlineExceeded:   504,
	CodeNotFound:           404,
	CodeAlreadyExists:      409,
	CodePermissionDenied:   403,
	CodeResourceExhausted:  429,
	CodeFailedPrecondition: 400,
	CodeAborted:            409,
	CodeOutOfRange:         400,
	CodeUnimplemented:      501,
	CodeInternal:           500,
	CodeUnavailable:        503,
	CodeDataLoss:           500,
	CodeUnauthenticated:    401,
}

// Valid reports whether c is a defined canonical status code in [CodeOK, CodeUnauthenticated].
func (c Code) Valid() bool {
	return c >= CodeOK && c <= CodeUnauthenticated
}

// IsError reports whether c is a valid non-OK error status code in [CodeCancelled, CodeUnauthenticated].
func (c Code) IsError() bool {
	return c >= CodeCancelled && c <= CodeUnauthenticated
}

// String returns the canonical UPPER_SNAKE_CASE name of c, or "CODE(n)" for undefined values.
func (c Code) String() string {
	if c.Valid() {
		return codeNames[c]
	}
	return "CODE(" + strconv.FormatInt(int64(c), 10) + ")"
}

// HTTPStatus returns the canonical HTTP status code for c, or 500 for undefined values.
func (c Code) HTTPStatus() int {
	if !c.Valid() {
		return 500
	}
	return codeHTTPStatus[c]
}

// ParseCode parses an exact canonical UPPER_SNAKE_CASE status code name.
// It returns (CodeOK, false) when name does not match a defined status code.
func ParseCode(name string) (Code, bool) {
	switch name {
	case "OK":
		return CodeOK, true
	case "CANCELLED":
		return CodeCancelled, true
	case "UNKNOWN":
		return CodeUnknown, true
	case "INVALID_ARGUMENT":
		return CodeInvalidArgument, true
	case "DEADLINE_EXCEEDED":
		return CodeDeadlineExceeded, true
	case "NOT_FOUND":
		return CodeNotFound, true
	case "ALREADY_EXISTS":
		return CodeAlreadyExists, true
	case "PERMISSION_DENIED":
		return CodePermissionDenied, true
	case "RESOURCE_EXHAUSTED":
		return CodeResourceExhausted, true
	case "FAILED_PRECONDITION":
		return CodeFailedPrecondition, true
	case "ABORTED":
		return CodeAborted, true
	case "OUT_OF_RANGE":
		return CodeOutOfRange, true
	case "UNIMPLEMENTED":
		return CodeUnimplemented, true
	case "INTERNAL":
		return CodeInternal, true
	case "UNAVAILABLE":
		return CodeUnavailable, true
	case "DATA_LOSS":
		return CodeDataLoss, true
	case "UNAUTHENTICATED":
		return CodeUnauthenticated, true
	default:
		return CodeOK, false
	}
}
