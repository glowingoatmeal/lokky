package lokky_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"

	"github.com/glowingoatmeal/lokky"
)

// Build your own API on top of a lokky store.
func ExampleStore_customAPI() {
	var store lokky.KV = lokky.NewStore()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /settings/{name}", func(writer http.ResponseWriter, request *http.Request) {
		value, _, err := store.Get(request.Context(), request.PathValue("name"))
		if errors.Is(err, lokky.ErrNoKey) {
			http.Error(writer, "setting not found", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(writer, "internal error", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(writer, value)
	})

	if err := store.Put(context.Background(), "theme", "dark", 0); err != nil {
		log.Fatal(err)
	}
	for _, path := range []string{"/settings/theme", "/settings/font"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		fmt.Println(response.Code, response.Body)
	}
	// Output:
	// 200 dark
	// 404 setting not found
}
