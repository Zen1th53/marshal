// Command shop prints what a basket costs.
package main

import (
	"fmt"

	"example.org/shop/internal/price"
	"example.org/shop/internal/store"
)

func main() {
	basket := store.Load()
	fmt.Println(price.Total(basket.Prices))
}
