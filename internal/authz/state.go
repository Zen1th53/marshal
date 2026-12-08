package authz

type BindingState string

const (
	StateUnbound BindingState = "unbound"
	StateBound   BindingState = "bound"
	StateChanged BindingState = "changed"
	StateRevoked BindingState = "revoked"
)
