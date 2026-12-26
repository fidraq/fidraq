(() => {
  "use strict"

  const tables = new Map()

  function loadTable(url) {
    if (!tables.has(url)) {
      tables.set(
        url,
        fetch(url, { credentials: "same-origin" })
          .then((res) => (res.ok ? res.json() : null))
          .catch(() => null),
      )
    }
    return tables.get(url)
  }

  function digitsOf(value) {
    return value
      .replace(/[٠-٩]/g, (d) => String(d.charCodeAt(0) - 0x0660))
      .replace(/[۰-۹]/g, (d) => String(d.charCodeAt(0) - 0x06f0))
      .replace(/[^0-9+]/g, "")
      .replace(/^00/, "+")
  }

  function names(lang) {
    if (typeof Intl.DisplayNames !== "function") {
      return (region) => region
    }
    const display = new Intl.DisplayNames([lang], { type: "region", fallback: "code" })
    return (region) => display.of(region) ?? region
  }

  function regionsByCode(table) {
    const out = new Map()
    for (const [region, code] of Object.entries(table.regions)) {
      const key = String(code)
      out.set(key, table.shared[key] ?? [region])
    }
    return out
  }

  function startPicker(select) {
    const box = select.closest("[data-phone-country]")
    const input = select.closest(".cell").querySelector('input[name="phone"]')
    const flag = box.querySelector("[data-flag]")
    const dial = box.querySelector("[data-code]")
    const trusted = new Set([select.value])
    let byCode = null
    let leading = {}

    flag.addEventListener("load", () => {
      flag.dataset.shown = ""
    })
    flag.addEventListener("error", () => {
      delete flag.dataset.shown
    })

    function show() {
      const option = select.selectedOptions[0]
      if (!option) {
        return
      }
      dial.textContent = `+${option.dataset.dial}`
      const source = new URL(`${select.dataset.flags}${option.value.toLowerCase()}.png`, document.baseURI).href
      if (flag.src !== source) {
        flag.src = source
      }
    }

    function regionOf(number) {
      if (!byCode || !number.startsWith("+")) {
        return null
      }
      const digits = number.slice(1)
      for (let length = 1; length <= 3; length++) {
        const regions = byCode.get(digits.slice(0, length))
        if (!regions) {
          continue
        }
        const rest = digits.slice(length)
        const named = regions.find((region) => leading[region] && new RegExp(`^(?:${leading[region]})`).test(rest))
        if (named) {
          return named
        }
        if (regions.includes(select.value) && trusted.has(select.value)) {
          return select.value
        }
        return regions[0]
      }
      return null
    }

    function follow() {
      const region = input ? regionOf(digitsOf(input.value)) : null
      if (region && region !== select.value) {
        select.value = region
      }
      show()
    }

    function fill(table) {
      if (!table) {
        return
      }
      const nameOf = names(select.dataset.lang)
      const collator = new Intl.Collator(select.dataset.lang)
      const current = select.value
      const options = Object.entries(table.regions)
        .map(([region, code]) => ({ region, code: String(code), name: nameOf(region) }))
        .sort((a, b) => collator.compare(a.name, b.name))
        .map(({ region, code, name }) => {
          const option = new Option(`${name} (⁦+${code}⁩)`, region, false, region === current)
          option.dataset.dial = code
          return option
        })
      select.replaceChildren(...options)
      select.value = current
      byCode = regionsByCode(table)
      leading = table.leading ?? {}
      follow()
    }

    show()
    loadTable(select.dataset.table).then(fill)
    if (select.disabled || !input) {
      return
    }
    input.addEventListener("input", follow)
    select.addEventListener("change", () => {
      if (document.activeElement === select) {
        trusted.add(select.value)
        show()
      } else {
        follow()
      }
    })
  }

  for (const select of document.querySelectorAll("[data-phone-country] select")) {
    startPicker(select)
  }
})()
