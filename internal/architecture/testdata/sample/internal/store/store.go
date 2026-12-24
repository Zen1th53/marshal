// Package store keeps baskets.
package store

// Basket is what a customer buys.
type Basket struct {
	Prices []int
}

// Load returns the basket.
func Load() Basket {
	return Basket{Prices: []int{100, 200}}
}
