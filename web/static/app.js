const themeButton = document.querySelector("[data-theme-toggle]")
if (themeButton) {
  const themeColor = document.querySelector('meta[name="theme-color"]')

  function showTheme(theme) {
    const dark = theme === "dark"
    themeButton.setAttribute("aria-label", dark ? "Switch to light mode" : "Switch to dark mode")
    themeButton.setAttribute("aria-pressed", dark ? "true" : "false")
    if (themeColor) themeColor.setAttribute("content", dark ? "#141210" : "#f6f4ef")
  }

  showTheme(document.documentElement.getAttribute("data-theme") || "light")
  themeButton.addEventListener("click", () => {
    const next = document.documentElement.getAttribute("data-theme") === "dark" ? "light" : "dark"
    document.documentElement.setAttribute("data-theme", next)
    localStorage.setItem("theme", next)
    showTheme(next)
  })
}

const copyButtons = document.querySelectorAll("[data-copy], [data-copy-target]")
copyButtons.forEach((button) => {
  button.addEventListener("click", async () => {
    const targetId = button.getAttribute("data-copy-target")
    const target = targetId ? document.getElementById(targetId) : null
    const value = target ? target.textContent : button.getAttribute("data-copy")
    const previous = button.textContent
    try {
      await navigator.clipboard.writeText(value)
      button.textContent = "Copied"
    } catch {
      button.textContent = "Copy failed"
    }
    setTimeout(() => {
      button.textContent = previous
    }, 1400)
  })
})

const idInput = document.querySelector("#custom-id")
const idStatus = document.querySelector("#id-status")
const form = document.querySelector("#store-form")
const textArea = document.querySelector("#text")
const byteCount = document.querySelector("#byte-count")

if (textArea && byteCount) {
  const encoder = new TextEncoder()
  const maxBytes = 1024 * 1024

  function formatBytes(n) {
    if (n < 1024) return n + " B"
    if (n < 1024 * 1024) return (n / 1024).toFixed(1) + " KB"
    return (n / (1024 * 1024)).toFixed(2) + " MB"
  }

  function updateByteCount() {
    const bytes = encoder.encode(textArea.value).length
    byteCount.textContent = formatBytes(bytes)
    byteCount.classList.toggle("over", bytes > maxBytes)
  }

  textArea.addEventListener("input", updateByteCount)
  updateByteCount()
}

if (textArea && form) {
  textArea.addEventListener("keydown", (event) => {
    if ((event.ctrlKey || event.metaKey) && event.key === "Enter") {
      event.preventDefault()
      const submit = form.querySelector("[type=submit]")
      if (submit && !submit.disabled) form.requestSubmit()
    }
  })
}

if (idInput && idStatus && form) {
  const submit = form.querySelector("[type=submit]")
  const idOk = /^[A-Za-z0-9_-]{1,64}$/
  const reserved = new Set(["static", "store", "raw", "health", "check", "robots.txt", "favicon.ico"])
  let timer
  let controller

  function setStatus(state, message) {
    idInput.dataset.state = state
    idStatus.textContent = message
    idStatus.className = "status"
    if (state === "available") idStatus.classList.add("ok")
    if (state === "taken" || state === "invalid") idStatus.classList.add("bad")
    if (submit) submit.disabled = state === "taken" || state === "invalid" || state === "checking"
  }

  async function check() {
    const id = idInput.value.trim()
    if (controller) controller.abort()
    if (id === "") {
      setStatus("empty", "")
      return
    }
    if (!idOk.test(id) || reserved.has(id)) {
      setStatus("invalid", "Use 1–64 letters, numbers, _ or -.")
      return
    }
    controller = new AbortController()
    setStatus("checking", "Checking…")
    try {
      const response = await fetch("/check/" + encodeURIComponent(id), {
        headers: { Accept: "application/json" },
        signal: controller.signal,
      })
      if (response.status === 429) {
        setStatus("error", "Too many checks. Try again in a moment.")
        return
      }
      const body = await response.json()
      if (idInput.value.trim() !== id) return
      if (body.available) setStatus("available", "Available")
      else if (body.reason === "taken") setStatus("taken", "Already taken")
      else setStatus("invalid", "Use 1–64 letters, numbers, _ or -.")
    } catch (err) {
      if (err.name === "AbortError") return
      setStatus("error", "Could not check that id.")
    }
  }

  idInput.addEventListener("input", () => {
    clearTimeout(timer)
    timer = setTimeout(check, 250)
  })

  form.addEventListener("submit", (event) => {
    const state = idInput.dataset.state
    if (state === "taken" || state === "invalid" || state === "checking") event.preventDefault()
  })

  if (idInput.value.trim() !== "") check()
}
