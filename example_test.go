package glide_test

import (
	"fmt"

	"github.com/bowerbird-si/laravel-go-glide"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	fmt.Println(glide.Version != "")
	// Output: true
}
