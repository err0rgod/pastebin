const button = document.querySelector("[data-copy]")
if (button) {
  button.addEventListener("click", async () => {
    const value = button.getAttribute("data-copy")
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
}
