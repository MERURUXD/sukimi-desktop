package suwayomi

// Requests can carry credentials. Preserve error chains for classification but expose only safe error categories in text.
type categorizedRequestError struct {
	kind  error
	cause error
}

func (e categorizedRequestError) Error() string        { return e.kind.Error() }
func (e categorizedRequestError) Is(target error) bool { return e.kind == target }
func (e categorizedRequestError) Unwrap() error        { return e.cause }
