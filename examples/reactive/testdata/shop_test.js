// Run after the /shop example loads. Exercise a private copy of the list.
(() => {
  const check = (ok, msg) => { if (!ok) throw new Error(msg) }
  const root = document.querySelector("main").cloneNode(true)
  const update = JetTemplate.bind(root)
  const rows = () => root.querySelectorAll("[data-jet-row]")
  const products = Array.from(rows(), row => {
    const item = { InStock: row.querySelector("em").textContent === "In stock" }
    for (const field of row.querySelectorAll("[data-jet]")) item[field.dataset.jet] = field.textContent
    return item
  })
  const [first, second] = rows()
  const apply = () => update({ Products: products })
  apply()
  check(first === rows()[0], "initial row replaced")
  const changes = new MutationObserver(() => {})
  changes.observe(root, { subtree: true, childList: true, characterData: true })
  apply()
  check(!changes.takeRecords().length, "unchanged list mutated")
  const price = first.querySelector("[data-jet=Price]")
  products[0].Price = "$7.00"
  apply()
  check(first === rows()[0] && price.textContent === "$7.00", "price update replaced row")
  const writes = changes.takeRecords()
  check(writes.length === 1 && writes[0].target === price, "extra DOM mutations")
  products[0].InStock = false
  products[0].Name = "<b>Tea</b>"
  let rejected = false
  try { update({ Products: [...products, {}] }) }
  catch (err) { rejected = err instanceof TypeError }
  check(rejected && !changes.takeRecords().length, "partial invalid update")
  apply()
  check(rows()[0].querySelector("em").textContent === "Sold out" && second === rows()[1], "branch update")
  check(!rows()[0].querySelector("b") && rows()[0].textContent.includes("<b>Tea</b>"), "text interpreted as markup")
  changes.disconnect()
  update({ Products: [] })
  check(!rows().length, "list not cleared")
  apply()
  check(rows().length === products.length, "list not restored")
  return true
})()
