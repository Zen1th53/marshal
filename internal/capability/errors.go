package capability

import "errors"

type ErrorCode string

const (
	CodeInvalidScope    ErrorCode = "CAP_INVALID_SCOPE"
	CodeDenied          ErrorCode = "CAP_DENIED"
	CodeExpired         ErrorCode = "CAP_EXPIRED"
	CodeRevoked         ErrorCode = "CAP_REVOKED"
	CodeSubjectMismatch ErrorCode = "CAP_SUBJECT_MISMATCH"
	CodeTaskMismatch    ErrorCode = "CAP_TASK_MISMATCH"
)

var (
	ErrInvalidScope    = &Error{Code: CodeInvalidScope, message: "capability scope is invalid"}
	ErrDenied          = &Error{Code: CodeDenied, message: "capability denied"}
	ErrExpired         = &Error{Code: CodeExpired, message: "capability grant expired"}
	ErrRevoked         = &Error{Code: CodeRevoked, message: "capability grant revoked"}
	ErrSubjectMismatch = &Error{Code: CodeSubjectMismatch, message: "capability subject mismatch"}
	ErrTaskMismatch    = &Error{Code: CodeTaskMismatch, message: "capability task mismatch"}
)

type Error struct {
	Code    ErrorCode
	message string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.message
}

func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	return ok && e != nil && other != nil && e.Code == other.Code
}

func (e *Error) Unwrap() error { return errors.New(string(e.Code)) }
