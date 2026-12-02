package domain

// SourceVerificationState is trusted server-generated evidence of the route
// used for verification. It is never accepted from application request bodies.
type SourceVerificationState struct {
	ConnectionID       ProviderConnectionID
	ConnectionRevision int64
	RoutingRevision    int64
}

// CheckSourceVerification rejects results obtained against a stale/disabled
// route. Nil evidence is retained only for untouched legacy links, so old local
// repository callers cannot accidentally bypass an explicitly configured route.
func CheckSourceVerification(expected *SourceVerificationState, current SourceVerificationState, enabled bool) error {
	if !enabled {
		return ErrConflict
	}
	if expected == nil {
		if current == (SourceVerificationState{}) {
			return nil
		}
		return ErrConflict
	}
	if *expected != current {
		return ErrConflict
	}
	return nil
}
