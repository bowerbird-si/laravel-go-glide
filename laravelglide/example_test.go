package laravelglide_test

import (
	"fmt"

	"github.com/bowerbird-si/laravel-go-glide"
	"github.com/bowerbird-si/laravel-go-glide/laravelglide"
)

func ExampleNew() {
	pkg := laravelglide.New(func(cfg *laravelglide.Config) {
		cfg.SignKey = "replace-with-32-byte-secret-key"
		cfg.Presets = map[string]glide.Params{
			"thumb": {"w": "200", "h": "200", "fit": "cover"},
		}
	})
	fmt.Println(pkg != nil)
	// Output: true
}
