package eidos

// Ptr returns a pointer to a copy of v. The optional fields of the request
// bodies are pointers, and Ptr builds them in one expression:
// eidos.Ptr("texto"), eidos.Ptr(int64(5)), eidos.Ptr(false).
func Ptr[T any](v T) *T { return &v }
