/* Moscovy client: CSRF, command palette, dialogs, drag & drop, shortcuts,
   markdown preview and paste-to-upload. */
(function () {
  "use strict";

  const csrf = () => {
    const m = document.querySelector('meta[name="csrf-token"]');
    return m ? m.content : "";
  };

  // --- CSRF for every standard POST form -------------------------------
  document.addEventListener(
    "submit",
    (e) => {
      const f = e.target;
      if (!(f instanceof HTMLFormElement)) return;
      const method = (f.getAttribute("method") || "get").toLowerCase();
      if (method !== "post") return;
      if (!f.querySelector('input[name="csrf_token"]')) {
        const input = document.createElement("input");
        input.type = "hidden";
        input.name = "csrf_token";
        input.value = csrf();
        f.appendChild(input);
      }
    },
    true
  );

  // --- HTMX requests carry the CSRF header -----------------------------
  document.body.addEventListener("htmx:configRequest", (e) => {
    e.detail.headers["X-CSRF-Token"] = csrf();
  });

  // --- palette ---------------------------------------------------------
  const palette = document.getElementById("palette");
  const paletteInput = document.getElementById("palette-input");
  const paletteResults = document.getElementById("palette-results");
  let paletteTimer = null;
  let paletteSeq = 0;
  let selected = 0;

  function paletteItems() {
    return Array.from(paletteResults.querySelectorAll(".palette-item"));
  }

  function selectResult(index) {
    const items = paletteItems();
    if (!items.length) return;
    selected = (index + items.length) % items.length;
    items.forEach((el, i) => el.classList.toggle("selected", i === selected));
  }

  function loadPalette(q) {
    const seq = ++paletteSeq;
    fetch("/palette?q=" + encodeURIComponent(q), {
      headers: { "X-CSRF-Token": csrf() },
      credentials: "same-origin",
    })
      .then((r) => r.text())
      .then((html) => {
        if (seq !== paletteSeq) return;
        paletteResults.innerHTML = html;
        selected = 0;
        const items = paletteItems();
        items.forEach((el, i) => {
          el.classList.toggle("selected", i === 0);
          el.addEventListener("mousemove", () => selectResult(i));
        });
      })
      .catch(() => {});
  }

  function openPalette() {
    if (!palette) return;
    palette.hidden = false;
    paletteInput.value = "";
    paletteInput.focus();
    loadPalette("");
  }

  function closePalette() {
    if (!palette) return;
    palette.hidden = true;
  }

  document.querySelectorAll("[data-open-palette]").forEach((btn) =>
    btn.addEventListener("click", openPalette)
  );

  if (palette) {
    palette.addEventListener("click", (e) => {
      if (e.target === palette) closePalette();
    });
    paletteInput.addEventListener("input", () => {
      clearTimeout(paletteTimer);
      const value = paletteInput.value;
      paletteTimer = setTimeout(() => loadPalette(value), 90);
    });
    paletteInput.addEventListener("keydown", (e) => {
      if (e.key === "ArrowDown") {
        e.preventDefault();
        selectResult(selected + 1);
      } else if (e.key === "ArrowUp") {
        e.preventDefault();
        selectResult(selected - 1);
      } else if (e.key === "Enter") {
        e.preventDefault();
        const items = paletteItems();
        if (items[selected]) window.location.href = items[selected].href;
      } else if (e.key === "Escape") {
        e.preventDefault();
        closePalette();
      }
    });
  }

  // --- dialogs ---------------------------------------------------------
  function openDialog(id) {
    const d = document.getElementById(id);
    if (d) {
      if (!d.open) d.showModal();
      const first = d.querySelector("input:not([type=hidden]), textarea, select");
      if (first) setTimeout(() => first.focus(), 30);
    }
  }

  function closeDialog(el) {
    const d = el.closest("dialog");
    if (d) d.close();
  }

  document.querySelectorAll("[data-open-project]").forEach((b) =>
    b.addEventListener("click", () => openDialog("project-dialog"))
  );
  document.querySelectorAll("[data-open-task]").forEach((b) =>
    b.addEventListener("click", () => {
      openDialog("task-dialog");
    })
  );
  document.querySelectorAll("[data-add-task]").forEach((b) =>
    b.addEventListener("click", () => {
      const state = document.getElementById("task-state");
      if (state && b.dataset.state) state.value = b.dataset.state;
      openDialog("task-dialog");
    })
  );
  document.querySelectorAll("[data-open-edit]").forEach((b) =>
    b.addEventListener("click", () => openDialog("edit-item"))
  );
  document.querySelectorAll("[data-close-dialog]").forEach((b) =>
    b.addEventListener("click", () => closeDialog(b))
  );
  document.querySelectorAll("dialog").forEach((d) => {
    d.addEventListener("click", (e) => {
      if (e.target === d) d.close();
    });
  });

  // Auto-open dialogs from query params.
  const params = new URLSearchParams(window.location.search);
  if (params.get("new") === "project") openDialog("project-dialog");
  if (params.get("new") === "1" || params.get("new") === "task") openDialog("task-dialog");
  if (params.get("edit") === "1") openDialog("edit-item");

  // --- mobile sidebar --------------------------------------------------
  document.querySelectorAll("[data-toggle-sidebar]").forEach((b) =>
    b.addEventListener("click", () => document.body.classList.toggle("sidebar-open"))
  );

  // --- card click navigation ------------------------------------------
  document.addEventListener("click", (e) => {
    const card = e.target.closest(".card[data-href]");
    if (!card) return;
    if (e.target.closest("a, button, form, input, textarea, select")) return;
    window.location.href = card.dataset.href;
  });

  // --- drag and drop ---------------------------------------------------
  const lists = document.querySelectorAll(".card-list[data-state-id]");
  if (lists.length && typeof Sortable !== "undefined") {
    lists.forEach((list) => {
      Sortable.create(list, {
        group: "cards",
        // Job cards are owned by the scheduler: never drag them into a
        // column that would disagree with Scribbles.
        filter: ".job-card",
        onMove: (evt) => !evt.dragged.classList.contains("job-card"),
        animation: 150,
        ghostClass: "sortable-ghost",
        dragClass: "sortable-drag",
        emptyInsertThreshold: 24,
        onEnd: async (evt) => {
          const item = evt.item;
          const id = item.dataset.id;
          const stateId = evt.to.dataset.stateId;
          if (!id || !stateId) return;
          const cards = Array.from(evt.to.querySelectorAll(".card"));
          const idx = cards.indexOf(item);
          const prev = idx > 0 ? Number(cards[idx - 1].dataset.position) : null;
          const next = idx >= 0 && idx < cards.length - 1 ? Number(cards[idx + 1].dataset.position) : null;
          let pos;
          if (prev !== null && next !== null) pos = (prev + next) / 2;
          else if (prev !== null) pos = prev + 1000;
          else if (next !== null) pos = next - 1000;
          else pos = 1000;
          try {
            const res = await fetch("/items/" + id + "/move", {
              method: "POST",
              headers: {
                "Content-Type": "application/json",
                "X-CSRF-Token": csrf(),
              },
              body: JSON.stringify({ state_id: Number(stateId), position: pos }),
            });
            if (!res.ok) {
              const data = await res.json().catch(() => ({}));
              toast(data.error || "Could not move card", true);
            }
          } catch (err) {
            toast("Could not move card", true);
          }
          window.location.reload();
        },
      });
    });
  }

  // --- toasts ----------------------------------------------------------
  function toast(message, isError) {
    let host = document.getElementById("toast-host");
    if (!host) {
      host = document.createElement("div");
      host.id = "toast-host";
      host.className = "toast-host";
      document.body.appendChild(host);
    }
    const el = document.createElement("div");
    el.className = "toast" + (isError ? " error" : "");
    el.textContent = message;
    host.appendChild(el);
    setTimeout(() => el.classList.add("show"), 10);
    setTimeout(() => {
      el.classList.remove("show");
      setTimeout(() => el.remove(), 250);
    }, 3200);
  }

  // --- markdown editor: preview, paste and drop uploads ---------------
  async function uploadFiles(files, textarea) {
    for (const file of files) {
      if (!file) continue;
      const fd = new FormData();
      fd.append("file", file, file.name || "pasted-image.png");
      try {
        const res = await fetch("/attachments", {
          method: "POST",
          headers: { "X-CSRF-Token": csrf() },
          body: fd,
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) {
          toast(data.error || "Upload failed", true);
          continue;
        }
        const insert = "\n![" + (data.filename || "image") + "](" + data.url + ")\n";
        textarea.setRangeText(insert, textarea.selectionStart, textarea.selectionEnd, "end");
        textarea.focus();
        textarea.dispatchEvent(new Event("input", { bubbles: true }));
        toast("Uploaded " + (data.filename || "file"));
      } catch (err) {
        toast("Upload failed", true);
      }
    }
  }

  document.querySelectorAll(".md-editor").forEach((textarea) => {
    const targetSelector = textarea.dataset.preview;
    const target = targetSelector ? document.querySelector(targetSelector) : null;
    let timer = null;

    const render = () => {
      if (!target) return;
      fetch("/preview", {
        method: "POST",
        headers: {
          "Content-Type": "application/x-www-form-urlencoded",
          "X-CSRF-Token": csrf(),
        },
        body: new URLSearchParams({ body: textarea.value }),
      })
        .then((r) => r.text())
        .then((html) => {
          target.innerHTML = html || '<p class="muted small">Nothing to preview yet.</p>';
        })
        .catch(() => {});
    };

    textarea.addEventListener("input", () => {
      clearTimeout(timer);
      timer = setTimeout(render, 350);
    });
    if (textarea.value.trim()) render();

    textarea.addEventListener("paste", (e) => {
      const files = e.clipboardData && e.clipboardData.files;
      if (files && files.length) {
        e.preventDefault();
        uploadFiles(files, textarea);
      }
    });
    textarea.addEventListener("dragover", (e) => e.preventDefault());
    textarea.addEventListener("drop", (e) => {
      const files = e.dataTransfer && e.dataTransfer.files;
      if (files && files.length) {
        e.preventDefault();
        uploadFiles(files, textarea);
      }
    });
  });

  // --- keyboard shortcuts ---------------------------------------------
  const isTyping = (el) => {
    if (!el) return false;
    const tag = el.tagName;
    return (
      tag === "INPUT" ||
      tag === "TEXTAREA" ||
      tag === "SELECT" ||
      el.isContentEditable
    );
  };

  let gPressed = false;
  let gTimer = null;

  function focusables() {
    return Array.from(
      document.querySelectorAll("[data-href]")
    ).filter((el) => el.offsetParent !== null);
  }

  function setFocus(items, index) {
    if (!items.length) return;
    const i = (index + items.length) % items.length;
    items.forEach((el) => el.classList.remove("focus"));
    const el = items[i];
    el.classList.add("focus");
    el.focus({ preventScroll: true });
    el.scrollIntoView({ block: "nearest", behavior: "smooth" });
  }

  document.addEventListener("keydown", (e) => {
    const typing = isTyping(e.target);

    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      if (palette && !palette.hidden) closePalette();
      else openPalette();
      return;
    }
    if (e.key === "Escape" && palette && !palette.hidden) {
      closePalette();
      return;
    }
    if (typing) return;

    if (e.key === "?") {
      e.preventDefault();
      const help = document.getElementById("help-dialog");
      if (help) help.showModal();
      return;
    }
    if (e.key === "/") {
      e.preventDefault();
      const search = document.getElementById("topbar-q");
      if (search) {
        search.focus();
        search.select();
      } else {
        openPalette();
      }
      return;
    }
    if (e.key === "g") {
      gPressed = true;
      clearTimeout(gTimer);
      gTimer = setTimeout(() => (gPressed = false), 900);
      return;
    }
    if (gPressed) {
      gPressed = false;
      if (e.key === "i") {
        e.preventDefault();
        window.location.href = "/inbox";
        return;
      }
      if (e.key === "d") {
        e.preventDefault();
        window.location.href = "/docs";
        return;
      }
      if (e.key === "p") {
        // The dashboard is the projects overview.
        e.preventDefault();
        window.location.href = "/";
        return;
      }
    }

    const items = focusables();
    const current = items.findIndex((el) => el.classList.contains("focus"));
    if (e.key === "j") {
      if (!items.length) return;
      e.preventDefault();
      setFocus(items, current < 0 ? 0 : current + 1);
      return;
    }
    if (e.key === "k") {
      if (!items.length) return;
      e.preventDefault();
      setFocus(items, current < 0 ? items.length - 1 : current - 1);
      return;
    }
    if (current >= 0 && !e.ctrlKey && !e.metaKey && !e.altKey) {
      const el = items[current];
      if (e.key === "Enter") {
        e.preventDefault();
        window.location.href = el.dataset.href;
      } else if (e.key === "e" && el.dataset.edit) {
        e.preventDefault();
        window.location.href = el.dataset.edit;
      } else if (e.key === "x" && el.dataset.id) {
        e.preventDefault();
        fetch("/items/" + el.dataset.id + "/complete", {
          method: "POST",
          headers: { "X-CSRF-Token": csrf() },
        }).then(() => window.location.reload());
      }
    }
  });
})();

  // --- project cards: drag to reorder ----------------------------------
  const projectGrid = document.querySelector("[data-sortable-projects]");
  if (projectGrid && typeof Sortable !== "undefined") {
    Sortable.create(projectGrid, {
      animation: 150,
      ghostClass: "sortable-ghost",
      draggable: "[data-project-id]",
      onEnd() {
        const ids = Array.from(projectGrid.querySelectorAll("[data-project-id]"))
          .map((el) => el.dataset.projectId)
          .filter(Boolean);
        const body = new FormData();
        body.append("ids", ids.join(","));
        fetch("/projects/reorder", {
          method: "POST",
          headers: { "X-CSRF-Token": csrf() },
          body,
          credentials: "same-origin",
        }).catch(() => location.reload());
      },
    });
  }

  // --- project banner: drag, drop or pick an image ---------------------
  const bannerField = document.querySelector("[data-banner-drop]");
  if (bannerField) {
    const input = bannerField.querySelector("[data-banner-input]");
    const fileInput = bannerField.querySelector("[data-banner-file]");
    const drop = bannerField.querySelector(".banner-drop");
    const preview = bannerField.querySelector("[data-banner-preview]");
    const status = bannerField.querySelector("[data-banner-status]");
    const pick = bannerField.querySelector("[data-banner-pick]");

    const showPreview = (url) => {
      if (!preview) return;
      if (url) {
        preview.style.backgroundImage = "url('" + url + "')";
        preview.classList.remove("empty");
      } else {
        preview.style.backgroundImage = "";
        preview.classList.add("empty");
      }
    };

    const upload = async (file) => {
      if (!file) return;
      if (!file.type.startsWith("image/")) {
        if (status) status.textContent = "Pick an image file (png, jpeg, gif, webp or svg).";
        return;
      }
      if (status) status.textContent = "Uploading…";
      const body = new FormData();
      body.append("file", file, file.name || "banner.png");
      try {
        const res = await fetch("/attachments", {
          method: "POST",
          headers: { "X-CSRF-Token": csrf() },
          body,
          credentials: "same-origin",
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) {
          if (status) status.textContent = data.error || "Upload failed.";
          return;
        }
        if (input) input.value = data.url;
        showPreview(data.url);
        if (status) status.textContent = "Uploaded. Save branding to keep it.";
      } catch (err) {
        if (status) status.textContent = "Upload failed.";
      }
    };

    if (pick && fileInput) pick.addEventListener("click", () => fileInput.click());
    if (fileInput) fileInput.addEventListener("change", () => upload(fileInput.files[0]));
    if (drop) {
      ["dragenter", "dragover"].forEach((evt) =>
        drop.addEventListener(evt, (e) => {
          e.preventDefault();
          drop.classList.add("dragging");
        })
      );
      ["dragleave", "drop"].forEach((evt) =>
        drop.addEventListener(evt, (e) => {
          e.preventDefault();
          drop.classList.remove("dragging");
        })
      );
      drop.addEventListener("drop", (e) => {
        const file = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0];
        upload(file);
      });
    }
    if (input) {
      input.addEventListener("change", () => showPreview(input.value.trim()));
    }
    showPreview(input ? input.value.trim() : "");
  }
