package httpsrv

func ptrTo[T any](v T) *T {
	return &v
}

func derefOr[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}
