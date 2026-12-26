(() => {
  "use strict"

  const tables = new Map()
  const SEPARATORS = /^[\s\-().\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]+/

  function loadTable(url) {
    if (!tables.has(url)) {
      tables.set(
        url,
        fetch(url)
          .then((res) => (res.ok ? res.json() : null))
          .catch(() => null),
      )
    }
    return tables.get(url)
  }

  function digitOf(char) {
    const code = char.charCodeAt(0)
    if (code >= 0x30 && code <= 0x39) {
      return char
    }
    if (code >= 0x660 && code <= 0x669) {
      return String(code - 0x660)
    }
    if (code >= 0x6f0 && code <= 0x6f9) {
      return String(code - 0x6f0)
    }
    return ""
  }

  function digitsOf(value) {
    return Array.from(value, digitOf).join("")
  }

  function international(value) {
    const chars = Array.from(value)
    const first = chars.findIndex((char) => char === "+" || digitOf(char) !== "")
    if (first < 0) {
      return null
    }
    if (chars[first] === "+") {
      return { start: first + 1, chars }
    }
    const next = chars.findIndex((char, i) => i > first && digitOf(char) !== "")
    if (digitOf(chars[first]) === "0" && next > first && digitOf(chars[next]) === "0") {
      return { start: next + 1, chars }
    }
    return null
  }

  function names(lang) {
    if (typeof Intl.DisplayNames !== "function") {
      return (region) => region
    }
    const display = new Intl.DisplayNames([lang], { type: "region", fallback: "code" })
    return (region) => display.of(region) ?? region
  }

  function trunkCutter(table) {
    return (code, digits) => {
      const trunk = table.trunk[code]
      if (!trunk) {
        return digits
      }
      const found = new RegExp(`^(?:${trunk.prefix})`).exec(digits)
      if (!found || found[0] === "") {
        return digits
      }
      const general = new RegExp(`^(?:${trunk.general})$`)
      const rest = digits.slice(found[0].length)
      return general.test(digits) && !general.test(rest) ? digits : rest
    }
  }

  function matcher(table) {
    const cache = new Map()
    const regex = (source) => {
      if (!cache.has(source)) {
        cache.set(source, new RegExp(source))
      }
      return cache.get(source)
    }
    const fits = (pattern, national) => (!pattern.lengths || pattern.lengths.includes(national.length)) && regex(`^(?:${pattern.pattern})$`).test(national)
    return (regions, national) =>
      regions.find((region) => {
        const leading = table.leading[region]
        if (leading) {
          return regex(`^(?:${leading})`).test(national)
        }
        const numbers = table.numbers[region]
        return numbers !== undefined && fits(numbers.general, national) && numbers.kinds.some((kind) => fits(kind, national))
      })
  }

  function startPicker(select) {
    const box = select.closest("[data-phone-country]")
    const input = select.closest(".cell").querySelector('input[name="phone"]')
    const locked = !input || input.hasAttribute("data-locked")
    const flag = box.querySelector("[data-flag]")
    const dial = box.querySelector("[data-code]")
    let table = null
    let byCode = new Map()
    let named = () => undefined
    let withoutTrunk = (code, digits) => digits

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

    function choose(code, digits) {
      const regions = byCode.get(code)
      if (!regions) {
        return null
      }
      if (regions.length === 1) {
        return regions[0]
      }
      return named(regions, withoutTrunk(code, digits)) ?? (regions.includes(select.value) ? select.value : regions[0])
    }

    function codeOf(value) {
      const found = international(value)
      if (!found) {
        return null
      }
      const { start, chars } = found
      let code = ""
      for (let i = start; i < chars.length && code.length < 3; i++) {
        const digit = digitOf(chars[i])
        if (!digit) {
          continue
        }
        code += digit
        if (byCode.has(code)) {
          return { code, end: chars.slice(0, i + 1).join("").length, rest: chars.slice(i + 1).join("").replace(SEPARATORS, "") }
        }
      }
      return { code: null, rest: chars.slice(start).join("") }
    }

    function moveCodeIntoPicker() {
      const value = input.value
      const found = codeOf(value)
      if (!found?.code) {
        return false
      }
      select.value = choose(found.code, digitsOf(found.rest))
      const removed = value.length - found.rest.length
      const caret = document.activeElement === input ? input.selectionStart : null
      input.value = found.rest
      if (caret !== null) {
        const at = Math.max(0, caret - removed)
        input.setSelectionRange(at, at)
      }
      return true
    }

    let echoing = false

    function follow(event) {
      if (echoing) {
        return
      }
      if (!table || locked) {
        show()
        return
      }
      const before = [input.value, select.value]
      if (input.value.replace(SEPARATORS, "") === "") {
        input.value = ""
      }
      const typed = event?.type === "input" && /^(insert|delete)/.test(event.inputType ?? "") && !/^insert(FromPaste|FromDrop|ReplacementText)/.test(event.inputType)
      const found = codeOf(input.value)
      const beforeTheCode = typed && found?.code && document.activeElement === input && input.selectionStart < found.end
      if (!beforeTheCode && !moveCodeIntoPicker()) {
        const code = String(table.regions[select.value])
        const regions = byCode.get(code)
        const region = regions && regions.length > 1 ? named(regions, withoutTrunk(code, digitsOf(input.value))) : undefined
        if (region) {
          select.value = region
        }
      }
      show()
      if (event?.type === "change" || before[0] !== input.value || before[1] !== select.value) {
        echoing = true
        input.dispatchEvent(new Event("input", { bubbles: true }))
        echoing = false
      }
    }

    function fill(loaded) {
      if (!loaded) {
        return
      }
      table = loaded
      const nameOf = names(select.dataset.lang)
      const collator = new Intl.Collator(select.dataset.lang)
      const current = select.value
      const options = Object.entries(table.regions)
        .map(([region, code]) => ({ region, code: String(code), name: nameOf(region) }))
        .sort((a, b) => collator.compare(a.name, b.name))
        .map(({ region, code, name }) => {
          const option = new Option(`${name} (\u2066+${code}\u2069)`, region, false, region === current)
          option.dataset.dial = code
          return option
        })
      select.replaceChildren(...options)
      select.value = current
      byCode = new Map()
      for (const [region, code] of Object.entries(table.regions)) {
        byCode.set(String(code), table.shared[String(code)] ?? [region])
      }
      named = matcher(table)
      withoutTrunk = trunkCutter(table)
      follow()
    }

    show()
    loadTable(select.dataset.table).then(fill)
    if (locked) {
      return
    }
    input.addEventListener("input", follow)
    select.addEventListener("change", follow)
  }

  for (const select of document.querySelectorAll("[data-phone-country] select")) {
    startPicker(select)
  }
})()
