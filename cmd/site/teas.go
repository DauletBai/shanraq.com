package main

import (
	"context"
	"net/http"

	"shanraq.com"
	"shanraq.com/api"
	"shanraq.com/resource"
	"shanraq.com/validation"
)

type teaInput struct {
	Name      string `json:"name"`
	Price     int64  `json:"price_tiyn"`
	Available bool   `json:"available"`
}
type tea struct {
	ID int64 `json:"id"`
	teaInput
}

func readTea(r *http.Request) (teaInput, error) {
	body, err := shanraq.Decode[struct {
		Name      string `json:"name"`
		Price     *int64 `json:"price_tiyn"`
		Available *bool  `json:"available"`
	}](r, 1<<20)
	if err != nil {
		return teaInput{}, err
	}
	fields := map[string]string{}
	validation.Check(fields, "name", body.Name, validation.Required, validation.Text)
	if body.Price == nil {
		fields["price_tiyn"] = "required"
	} else if *body.Price < 0 {
		fields["price_tiyn"] = "min"
	}
	if body.Available == nil {
		fields["available"] = "required"
	}
	if len(fields) > 0 {
		return teaInput{}, &shanraq.Problem{Status: 422, Code: "validation_failed", Fields: fields}
	}
	return teaInput{body.Name, *body.Price, *body.Available}, nil
}

// This disposable collection is separate from the public tea menu.
func demoAPI(service *api.API) {
	store := api.Memory[tea, teaInput]{Memory: resource.NewMemory(func(id int64, in teaInput) tea { return tea{id, in} })}
	for _, in := range []teaInput{{"Milk tea", 65000, true}, {"Sea buckthorn tea", 120000, true}, {"Millet tea", 95000, false}, {"Mint tea", 80000, true}} {
		_, _ = store.Create(context.Background(), in)
	}
	api.Register(service, "teas", store, readTea, func(t tea) int64 { return t.ID },
		api.Column("name", func(t tea) string { return t.Name }),
		api.Column("price_tiyn", func(t tea) int64 { return t.Price }),
		api.Column("available", func(t tea) bool { return t.Available }))
	service.Docs()
}
