// The cloud browser viewer: shows the server's browser and sends it the
// user's clicks, scrolling and typing. See cloud_browser.go.
(() => {
  const img = document.getElementById("screen");
  const kbd = document.getElementById("kbd");
  const address = document.getElementById("address");
  if (!img || !kbd) return;
  const base = location.pathname;
  let seq = 0;

  const wait = (ms) => new Promise((done) => setTimeout(done, ms));

  async function frames() {
    for (;;) {
      let r, blob;
      try {
        r = await fetch(base + "/frame?after=" + seq, { cache: "no-store" });
        if (r.status === 200) blob = await r.blob();
      } catch {
        // A dropped connection, before or during the body: ask again.
        await wait(1000);
        continue;
      }
      if (r.status === 204) continue;
      if (r.status !== 200) {
        // The browser is done: the page shows what happened.
        location.reload();
        return;
      }
      // Only now, so a frame whose body failed is asked for again.
      seq = Number(r.headers.get("X-Frame")) || seq;
      // The site the browser is on, like an address bar.
      const site = r.headers.get("X-Address");
      if (address && site) {
        const secure = site.startsWith("https://");
        address.textContent = (secure ? "\u{1F512} " : "Not secure: ") + site.replace(/^https?:\/\//, "");
      }
      const url = URL.createObjectURL(blob);
      const old = img.src;
      img.src = url;
      if (old.startsWith("blob:")) URL.revokeObjectURL(old);
    }
  }

  // Inputs go one after another, in order.
  let queue = Promise.resolve();
  function send(ev) {
    queue = queue
      .then(() =>
        fetch(base + "/input", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(ev),
        }),
      )
      .catch(() => {});
  }

  function pos(e) {
    const r = img.getBoundingClientRect();
    return { x: (e.clientX - r.left) / r.width, y: (e.clientY - r.top) / r.height };
  }

  img.addEventListener("click", (e) => {
    send({ t: "click", ...pos(e) });
    // A focused text box brings up the phone's keyboard and takes typing.
    kbd.focus({ preventScroll: true });
  });
  img.addEventListener(
    "wheel",
    (e) => {
      e.preventDefault();
      send({ t: "wheel", ...pos(e), dx: e.deltaX, dy: e.deltaY });
    },
    { passive: false },
  );
  let touchY = null;
  img.addEventListener("touchstart", (e) => { touchY = e.touches[0].clientY; }, { passive: true });
  img.addEventListener(
    "touchmove",
    (e) => {
      if (touchY === null) return;
      const y = e.touches[0].clientY;
      if (Math.abs(y - touchY) > 8) {
        e.preventDefault();
        send({ t: "wheel", ...pos(e.touches[0]), dx: 0, dy: (touchY - y) * 2 });
        touchY = y;
      }
    },
    { passive: false },
  );

  const keys = new Set(["Enter", "Backspace", "Tab", "Delete", "Escape", "ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End"]);
  kbd.addEventListener("keydown", (e) => {
    if (e.isComposing || !keys.has(e.key)) return;
    e.preventDefault();
    send({ t: "key", key: e.key });
  });
  // Phones send no key codes for these; they arrive as edits.
  kbd.addEventListener("beforeinput", (e) => {
    if (e.inputType === "deleteContentBackward" && !kbd.value) {
      e.preventDefault();
      send({ t: "key", key: "Backspace" });
    } else if (e.inputType === "insertLineBreak" || e.inputType === "insertParagraph") {
      e.preventDefault();
      send({ t: "key", key: "Enter" });
    }
  });
  // The server takes at most 4096 bytes of text at once: send it in pieces
  // of 1000 characters (code points, so no emoji is split), at most 4000 bytes.
  const sendText = (text) => {
    const chars = Array.from(text);
    for (let i = 0; i < chars.length; i += 1000) {
      send({ t: "text", text: chars.slice(i, i + 1000).join("") });
    }
  };
  kbd.addEventListener("paste", (e) => {
    e.preventDefault();
    const text = e.clipboardData.getData("text/plain");
    if (text) sendText(text);
  });
  const flush = () => {
    if (kbd.value) {
      sendText(kbd.value);
      kbd.value = "";
    }
  };
  kbd.addEventListener("input", (e) => { if (!e.isComposing) flush(); });
  kbd.addEventListener("compositionend", flush);
  kbd.addEventListener("focus", () => img.classList.add("typing"));
  kbd.addEventListener("blur", () => img.classList.remove("typing"));

  frames();
})();
