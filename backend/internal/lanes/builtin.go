package lanes

// Builtins returns the registry of keyless lanes this build ships with.
//
// The empty registry is a valid state (iteration 0 of the keyless loop); the
// shipped table carries the measured keyless lanes — ADR
// docs/decisions/keyless-lanes.md, ledgers under
// devdocs/plans/keyless-lanes/. A malformed built-in is a programmer error,
// but it still returns an error rather than panicking: the boot path decides
// what a broken table means, and a test can assert on it.
func Builtins() (*Registry, error) {
	r := New()
	for _, lane := range []Lane{Kilo(), Ovh(), Flm(), ApiAiFree(), Pollinations()} {
		if err := r.Register(lane); err != nil {
			return nil, err
		}
	}
	return r, nil
}
