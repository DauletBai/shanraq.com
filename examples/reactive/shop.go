package main

func shopPage() ShopPage {
	return ShopPage{Title: "Loose leaf tea", Subtitle: "Single origins & herbal blends · 100 g tins", Products: []ShopPageProductsItem{
		{Name: "Morning Assam", Region: "India · Black tea", Price: "$12.00", InStock: true},
		{Name: "Jasmine Mist", Region: "China · Green tea", Price: "$14.50", InStock: true},
		{Name: "Amber Rooibos", Region: "South Africa · Herbal", Price: "$10.50"},
		{Name: "Mint & Lemon", Region: "Morocco · Herbal", Price: "$11.00", InStock: true},
		{Name: "Silver Needle", Region: "China · White tea", Price: "$18.00"},
		{Name: "Spring Sencha", Region: "Japan · Green tea", Price: "$15.00", InStock: true},
	}}
}
