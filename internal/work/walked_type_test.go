//go:build unix

package work

import (
	"strings"
	"testing"
)

const (
	cartAlone = `package main

import (
	"fmt"
	"os"

	"project/src/basket"
)

func main() {
	var cart basket.Cart
	// Until goods.List is available, Display falls back to product IDs.
	var names map[string]string
	for {
		var id string
		var quantity int
		if _, err := fmt.Scan(&id, &quantity); err != nil {
			return
		}
		if err := cart.Set(id, quantity); err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		fmt.Print(cart.Display(names))
	}
}
`
	ordersConnected = `package main

import (
	"fmt"
	"io"

	"project/src/goods"
	"project/src/orders"
)

var store orders.Store

func main() {
	fmt.Println("Available goods:")
	for _, product := range goods.List() {
		fmt.Printf("%s: %s (%d cents)\n", product.ID, product.Name, product.Cents)
	}

	fmt.Println("Enter product IDs, separated by spaces or newlines:")
	quantities := make(map[string]int)
	var id string
	for {
		if _, err := fmt.Scan(&id); err == io.EOF {
			break
		} else if err != nil {
			fmt.Println("Input error:", err)
			return
		}
		product, ok := goods.Find(id)
		if !ok {
			fmt.Printf("Unknown product: %s\n", id)
			continue
		}
		quantities[id]++
		fmt.Printf("Selected: %s (%d cents)\n", product.Name, product.Cents)
	}

	if len(quantities) == 0 {
		return
	}
	lines := make([]orders.Line, 0, len(quantities))
	for _, product := range goods.List() {
		if quantity := quantities[product.ID]; quantity > 0 {
			lines = append(lines, orders.Line{
				ID: product.ID, Name: product.Name,
				Cents: product.Cents, Quantity: quantity,
			})
		}
	}
	order, err := store.Place(lines)
	if err != nil {
		fmt.Println("Could not place order:", err)
		return
	}
	fmt.Printf("Order %d: %d cents\n", order.ID, order.TotalCents)
}
`
	cartBesideOrders = `package main

import (
	"fmt"
	"io"

	"project/src/basket"
	"project/src/goods"
	"project/src/orders"
)

var store orders.Store

func main() {
	fmt.Println("Available goods:")
	names := make(map[string]string)
	for _, product := range goods.List() {
		names[product.ID] = product.Name
		fmt.Printf("%s: %s (%d cents)\n", product.ID, product.Name, product.Cents)
	}

	fmt.Println("Enter product IDs, separated by spaces or newlines:")
	var cart basket.Cart
	var id string
	for {
		if _, err := fmt.Scan(&id); err == io.EOF {
			break
		} else if err != nil {
			fmt.Println("Input error:", err)
			return
		}
		product, ok := goods.Find(id)
		if !ok {
			fmt.Printf("Unknown product: %s\n", id)
			continue
		}
		if err := cart.Set(id, cart.Items()[id]+1); err != nil {
			fmt.Println(err)
			continue
		}
		fmt.Printf("Selected: %s (%d cents)\n", product.Name, product.Cents)
	}

	fmt.Print(cart.Display(names))
	quantities := cart.Items()
	if len(quantities) == 0 {
		return
	}
	lines := make([]orders.Line, 0, len(quantities))
	for _, product := range goods.List() {
		if quantity := quantities[product.ID]; quantity > 0 {
			lines = append(lines, orders.Line{
				ID: product.ID, Name: product.Name,
				Cents: product.Cents, Quantity: quantity,
			})
		}
	}
	order, err := store.Place(lines)
	if err != nil {
		fmt.Println("Could not place order:", err)
		return
	}
	fmt.Printf("Order %d: %d cents\n", order.ID, order.TotalCents)
}
`
)

// cartShop is the shop of the walk. The branch offers a type, and all it does are methods of that type.
func cartShop(main string, turns ...string) attempt {
	c := attempt{folder: "src/basket", order: "Implement basket only.",
		project: map[string]string{"src/main.go": main,
			"src/node.json":        `{"address":"","does":"Connects the goods list, basket and order.","children":["goods","basket","orders"]}`,
			"src/goods/node.json":  `{"address":"goods","children":[]}`,
			"src/basket/node.json": `{"address":"basket","children":[]}`,
			"src/orders/node.json": `{"address":"orders","children":[]}`},
		worker: map[string]string{"src/basket/cart.go": "package basket\n\n// Cart holds quantities by product ID. Its zero value is an empty cart.\ntype Cart struct{ items map[string]int }\n\nfunc (c *Cart) Set(id string, quantity int) error { return nil }\n\nfunc (c *Cart) Items() map[string]int { return nil }\n\nfunc (c *Cart) Display(names map[string]string) string { return \"\" }\n"},
		join:   []string{"src/main.go Connect goods selection to basket.Cart, pass an ID-to-name map from goods.List() to Cart.Display(), show its output, and use Cart.Items() when placing orders."}}
	for _, text := range turns {
		c.turns = append(c.turns, map[string]string{"src/main.go": text})
	}
	return c
}

// The connection was right each time, built and passed its tests, and was refused three times.
func TestABranchThatIsUsedThroughItsTypeIsConnected(t *testing.T) {
	t.Run("before the other branches are there", func(t *testing.T) {
		cartShop("package main\n\nfunc main() {}\n", cartAlone).acceptedAfterConnect(t)
	})
	t.Run("beside the other branches", func(t *testing.T) {
		cartShop(ordersConnected, cartBesideOrders).acceptedAfterConnect(t)
	})
	t.Run("but not by its type alone", func(t *testing.T) {
		main := "package main\n\nimport \"project/src/basket\"\n\nvar cart basket.Cart\n\nfunc main() {}\n"
		if _, _, _, last := cartShop("package main\n\nfunc main() {}\n", main).connect(t); last.Kind != Failed || !strings.Contains(last.Text, "could not find a new call") {
			t.Error("connected, and nothing calls the branch: ", last)
		}
	})
	t.Run("and stays connected when another branch comes", func(t *testing.T) {
		c := cartShop(cartAlone, ordersConnected)
		c.folder, c.worker = "src/orders", map[string]string{"src/orders/store.go": "package orders\n"}
		c.join = []string{"src/main.go Build order lines from basket quantities and goods details, then call Place on a shared orders.Store."}
		if _, _, sent, last := c.connect(t); last.Kind != Failed || !strings.Contains(last.Text, "took the use of src/basket out of src/main.go") || len(sent) != 2 {
			t.Errorf("the basket is gone without a word: %d turns, %v", len(sent), last)
		}
	})
}
