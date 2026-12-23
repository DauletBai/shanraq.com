const root = document.querySelector("main")
const update = JetTemplate.bind(root)
if (root.querySelector("[data-jet-list]")) shop()
else {
  const tick = () => update({ Time: new Date().toLocaleTimeString() })
  tick()
  setInterval(tick, 1000)
}

function shop() {
  document.title = "Shanraq Tea House"
  const sheet = document.createElement("link")
  sheet.rel = "stylesheet"
  sheet.href = "/static/shop.css"
  document.head.append(sheet)

  const products = Array.from(root.querySelectorAll("[data-jet-row]"), row => {
    const item = { InStock: row.querySelector("em").textContent === "In stock" }
    for (const field of row.querySelectorAll("[data-jet]")) item[field.dataset.jet] = field.textContent
    return item
  })
  const tools = document.createElement("div")
  tools.className = "tools"
  const query = document.createElement("input")
  query.type = "search"
  query.placeholder = "Search teas or origins"
  query.setAttribute("aria-label", query.placeholder)
  const filter = document.createElement("button")
  filter.textContent = "In stock only"
  filter.setAttribute("aria-pressed", "false")
  const sort = document.createElement("select")
  sort.setAttribute("aria-label", "Sort by")
  sort.add(new Option("Featured", ""))
  sort.add(new Option("Price ↑", "asc"))
  sort.add(new Option("Price ↓", "desc"))
  const count = document.createElement("output")
  tools.append(query, filter, sort, count)
  root.querySelector("header").after(tools)

  function refresh() {
    const q = query.value.trim().toLowerCase()
    const shown = products.filter(p =>
      (filter.getAttribute("aria-pressed") !== "true" || p.InStock) &&
      (p.Name + " " + p.Region).toLowerCase().includes(q))
    if (sort.value) shown.sort((a, b) =>
      (Number(a.Price.slice(1)) - Number(b.Price.slice(1))) * (sort.value === "asc" ? 1 : -1))
    update({ Products: shown })
    count.textContent = shown.length ? shown.length + (shown.length === 1 ? " tea" : " teas") : "No matches"
  }
  query.oninput = sort.onchange = refresh
  filter.onclick = () => {
    filter.setAttribute("aria-pressed", filter.getAttribute("aria-pressed") !== "true" ? "true" : "false")
    refresh()
  }
  refresh()
}
