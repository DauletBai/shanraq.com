package main

import (
	"bytes"
	"embed"
	template "shanraq.com/jettmpl/layout"
	"strings"
	"sync"
	"testing"
)

//go:embed views/native/*.html
var pages embed.FS

func TestShopEquivalence(t *testing.T) {
	ref := template.New("root")
	for _, name := range []string{"shop", "card", "layout"} {
		data, err := pages.ReadFile("views/native/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		template.Must(ref.New(name).Parse(string(data)))
	}
	data := shopPage()
	data.Products[0].Name = "</span><script> + шай & '茶' \"\x00"
	for _, n := range []int{0, 1, len(data.Products)} {
		p := data
		p.Products = data.Products[:n]
		var want bytes.Buffer
		if err := ref.ExecuteTemplate(&want, "shop", p); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				r := p.Reply()
				if r.Status != 200 || !bytes.Equal(r.Body, want.Bytes()) {
					t.Errorf("wrong result for %d rows", n)
					return
				}
				r.Body[0] = '!'
				live := p.Live()
				if live.Status != 200 || bytes.Count(live.Body, []byte("<div data-jet-row>")) != n ||
					bytes.Count(live.Body, []byte(`<div data-jet-list="Products"><template>`)) != 1 ||
					bytes.Contains(live.Body, []byte("<script>")) || !bytes.Contains(live.Body, []byte(`<template data-jet-unless="InStock">`)) {
					t.Errorf("wrong bindings for %d rows", n)
				}
			})
		}
		wg.Wait()
	}
}

func TestShopLimits(t *testing.T) {
	for _, p := range []ShopPage{
		{Title: "confidential", Products: make([]ShopPageProductsItem, 513)},
		{Title: "confidential", Products: []ShopPageProductsItem{{Name: "\xff"}}},
		{Title: "confidential", Subtitle: strings.Repeat("&", 14000)},
	} {
		for _, r := range [][]byte{p.Reply().Body, p.Live().Body} {
			if bytes.Contains(r, []byte("confidential")) {
				t.Fatal("partial page returned")
			}
		}
		if p.Reply().Status != 500 || p.Live().Status != 500 {
			t.Fatal("invalid page accepted")
		}
	}
}
