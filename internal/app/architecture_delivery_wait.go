package app

// architectureDeliveryWait is a stop that only an owner-accepted architecture
// can release. Ordinary delivery stops still return to the caller.
type architectureDeliveryWait struct {
	revision int64
	previous string
	head     string // when a proposal must be generated, the integrated source
}

func (*architectureDeliveryWait) Error() string {
	return "delivery awaits an accepted architecture revision"
}
