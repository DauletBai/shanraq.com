// Bind the trusted page once. Dynamic strings never become markup.
window.JetTemplate = (() => {
  const fieldsIn = "span[data-jet]"
  const conditions = "template[data-jet-if], template[data-jet-unless]"

  function schema(root, types) {
    for (const field of root.querySelectorAll(fieldsIn)) types.set(field.dataset.jet, "string")
    for (const branch of root.querySelectorAll(conditions)) {
      types.set(branch.dataset.jetIf || branch.dataset.jetUnless, "boolean")
      schema(branch.content, types)
    }
    return types
  }

  function fill(root, item) {
    for (const branch of root.querySelectorAll(conditions)) {
      const { jetIf, jetUnless } = branch.dataset
      if (item[jetIf || jetUnless] === Boolean(jetIf)) {
        fill(branch.content, item)
        branch.replaceWith(branch.content)
      } else branch.remove()
    }
    for (const field of root.querySelectorAll(fieldsIn)) field.textContent = item[field.dataset.jet]
  }

  function bindList(list) {
    const prototype = list.firstElementChild.content
    const types = schema(prototype, new Map())
    const flags = [...types.keys()].filter(key => types.get(key) === "boolean")
    let cache = []
    return (items) => {
      if (!Array.isArray(items) || items.length > 512) throw new TypeError("Expected up to 512 rows")
      const rows = []
      for (const value of items) {
        if (!value || typeof value !== "object" || Array.isArray(value)) throw new TypeError("Expected a row")
        // Snapshot primitive values even when callers edit the same object in place.
        const item = { ...value }
        if (Object.keys(item).length !== types.size) throw new TypeError("Expected a complete row")
        for (const [key, type] of types) {
          if (!Object.hasOwn(item, key) || typeof item[key] !== type) throw new TypeError("Invalid row field")
        }
        const old = list.children[rows.length + 1]
        const prev = cache[rows.length]
        if (prev && prev.row === old && flags.every(key => prev.item[key] === item[key])) {
          rows.push({ row: old, fields: prev.fields, item })
          continue
        }
        let row = document.createElement("div")
        row.dataset.jetRow = ""
        row.append(prototype.cloneNode(true))
        fill(row, item)
        if (old && old.isEqualNode(row)) row = old
        rows.push({ row, fields: row.querySelectorAll(fieldsIn), item })
      }
      return () => {
        for (const [i, { row, fields, item }] of rows.entries()) {
          const old = list.children[i + 1]
          if (!old) list.append(row)
          else if (old !== row) old.replaceWith(row)
          else for (const field of fields) {
            const text = item[field.dataset.jet]
            if (field.textContent !== text) field.textContent = text
          }
        }
        while (list.children.length > rows.length + 1) list.lastElementChild.remove()
        cache = rows
      }
    }
  }

  function bind(root) {
    const fields = new Map()
    const lists = new Map()
    for (const node of root.querySelectorAll(fieldsIn)) {
      if (node.closest("[data-jet-list]")) continue
      const key = node.dataset.jet
      if (!fields.has(key)) fields.set(key, [])
      fields.get(key).push(node)
    }
    for (const list of root.querySelectorAll("[data-jet-list]")) {
      lists.set(list.dataset.jetList, bindList(list))
    }
    return function update(changes) {
      // Validate and prepare every change before touching the visible page.
      const entries = Object.entries(changes)
      const patches = []
      for (const [key, value] of entries) {
        if (lists.has(key)) patches.push(lists.get(key)(value))
        else if (!fields.has(key) || typeof value !== "string") throw new TypeError("Expected a known field")
      }
      for (const patch of patches) patch()
      for (const [key, value] of entries) {
        for (const node of fields.get(key) || []) {
          if (node.textContent !== value) node.textContent = value
        }
      }
    }
  }
  return Object.freeze({ bind })
})()
