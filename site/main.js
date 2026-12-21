/* murdr.ai landing page interactions */

(() => {
  /**
   * Drop finished PNG/WebP captures into site/assets/screenshots/ and set the
   * corresponding path below to automatically replace its wireframe placeholder.
   * Keep values `null` while placeholders are active so the browser never logs 404s.
   */
  const SCREENSHOTS = {
    heroFleet: null,       // e.g. "assets/screenshots/hero-fleet.png"
    workspace: null,       // e.g. "assets/screenshots/chat-workspace.png"
    workingGroups: null,   // e.g. "assets/screenshots/working-groups.png"
    skillsSchedules: null, // e.g. "assets/screenshots/contexts-skills.png"
    terminal: null,        // e.g. "assets/screenshots/web-terminal.png"
    iosApp: null           // e.g. "assets/screenshots/ios-app.png"
  }

  // 1. Hydrate real screenshots when configured in SCREENSHOTS.
  document.querySelectorAll("[data-screenshot-slot]").forEach((container) => {
    const key = container.getAttribute("data-screenshot-slot")
    const src = SCREENSHOTS[key]
    if (!src) return

    const img = document.createElement("img")
    img.src = src
    img.alt = container.getAttribute("data-screenshot-alt") || "murdr.ai screenshot"
    img.className = "screenshot-real"
    img.loading = key === "heroFleet" ? "eager" : "lazy"
    img.decoding = "async"
    img.addEventListener("load", () => {
      container.replaceChildren(img)
    })
  })

  // 2. Interactive Product Tour tabs (click + Left/Right/Home/End keyboard nav).
  const tabList = document.querySelector('[role="tablist"]')
  if (tabList) {
    const tabs = Array.from(tabList.querySelectorAll('[role="tab"]'))

    const activateTab = (tab, focus = false) => {
      tabs.forEach((t) => {
        const selected = t === tab
        t.setAttribute("aria-selected", String(selected))
        t.tabIndex = selected ? 0 : -1
        const panelId = t.getAttribute("aria-controls")
        const panel = panelId ? document.getElementById(panelId) : null
        if (panel) panel.hidden = !selected
      })
      if (focus) tab.focus()
    }

    tabs.forEach((tab, idx) => {
      tab.addEventListener("click", () => activateTab(tab))
      tab.addEventListener("keydown", (e) => {
        if (e.key === "ArrowRight") {
          e.preventDefault()
          activateTab(tabs[(idx + 1) % tabs.length], true)
        } else if (e.key === "ArrowLeft") {
          e.preventDefault()
          activateTab(tabs[(idx - 1 + tabs.length) % tabs.length], true)
        } else if (e.key === "Home") {
          e.preventDefault()
          activateTab(tabs[0], true)
        } else if (e.key === "End") {
          e.preventDefault()
          activateTab(tabs[tabs.length - 1], true)
        }
      })
    })

    // Allow nav links (e.g. "iOS App") to jump straight to a specific tour tab.
    document.querySelectorAll("[data-jump-tab]").forEach((link) => {
      link.addEventListener("click", () => {
        const targetId = link.getAttribute("data-jump-tab")
        const targetTab = targetId ? document.getElementById(targetId) : null
        if (targetTab) activateTab(targetTab)
      })
    })
  }

  // 3. Copy-to-clipboard buttons.
  document.querySelectorAll("[data-copy-text]").forEach((btn) => {
    const defaultLabel = btn.textContent.trim()
    let timer = null

    btn.addEventListener("click", async () => {
      const text = btn.getAttribute("data-copy-text") || ""
      try {
        await navigator.clipboard.writeText(text)
      } catch {
        const ta = document.createElement("textarea")
        ta.value = text
        ta.setAttribute("readonly", "")
        ta.style.position = "absolute"
        ta.style.left = "-9999px"
        document.body.appendChild(ta)
        ta.select()
        document.execCommand("copy")
        document.body.removeChild(ta)
      }

      btn.textContent = "Copied"
      btn.classList.add("is-copied")
      clearTimeout(timer)
      timer = setTimeout(() => {
        btn.textContent = defaultLabel
        btn.classList.remove("is-copied")
      }, 1800)
    })
  })

  // 4. Mobile menu toggle.
  const menuBtn = document.getElementById("nav-toggle")
  const mobileMenu = document.getElementById("mobile-menu")
  if (menuBtn && mobileMenu) {
    menuBtn.addEventListener("click", () => {
      const open = mobileMenu.classList.toggle("is-open")
      menuBtn.setAttribute("aria-expanded", String(open))
    })
    mobileMenu.querySelectorAll("a").forEach((link) => {
      link.addEventListener("click", () => {
        mobileMenu.classList.remove("is-open")
        menuBtn.setAttribute("aria-expanded", "false")
      })
    })
  }
})()
