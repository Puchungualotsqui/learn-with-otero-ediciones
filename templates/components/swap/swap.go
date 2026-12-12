package swap

// Mode describes where a rendered component is placed by HTMX.
type Mode int

const (
	// Target replaces the normal hx-target element.
	Target Mode = iota
	// OOB marks the component for an out-of-band swap.
	OOB
)
