/**
 * thumbnailer :: web app
 */

document.addEventListener("DOMContentLoaded", ev => {
	const scheme = localStorage.getItem("scheme");
	if (scheme) {
		if (scheme == "light") document.body.classList.add("light");
		else document.body.classList.remove("light");
	} else {
		if (window.matchMedia("(prefers-color-scheme: light)").matches) document.body.classList.add("light");
		else document.body.classList.remove("light");
	}

	// settings in effect (refer to settings.go), changed via the settings panel
	const settings = new URLSearchParams(document.body.dataset.set);
	let dWidth = parseInt(settings.get("w"), 10);
	let dFit = settings.get("fit") == "true";
	const gen = document.body.dataset.gen; // index the ids belong to
	const page = parseInt(document.body.dataset.page, 10);
	const maxHeight = window.innerHeight * 0.85;

    const images = document.querySelectorAll('ul.flex li img');
	const lightbox = document.getElementById('lightbox');
	const lightboxImage = document.getElementById('lightboxImage');
	const lightboxClose = document.getElementById('lightboxClose');

	// touch device
	let lastTouchX = 0;
	let lastTouchY = 0;
	let isPanning = false;
	let pinchStartDist = 0;
	let touchEndX = 0;
	const swipeThreshold = 100;

	// transformers
	let rot = [];
	let scale = 1;
	const scaleStep = 0.33;
	const minScale = 1.00;
	const maxScale = 10;

	let translateX = 0;
	let translateY = 0;
	let lastMouseX = 0;
	let lastMouseY = 0;

	const tfGetDegrees = (deg, dir) => {
		if (dir == "r") deg += 90; 
		else if (dir == "l") deg = (deg == 0 ? 360 : deg) - 90;
		return (deg % 360 + 360) % 360;
	};

	const transform = (ro=false, imageID=null) => {
		if (ro) {
			scale = 1;
			translateX = 0;
			translateY = 0;
			lightboxImage.style.transition = "none";
			lightboxImage.style.transform = "";

			if (rot.hasOwnProperty(imageID)) lightboxImage.style.transform = `rotate(${rot[imageID]}deg)`;
			else lightboxImage.style.transform = "";

			// apply without animating, then restore: navigation waits for the fade's transitionend
			void lightboxImage.offsetWidth;
			lightboxImage.style.transition = "";
			return;
		}

		// auto-recenter if image can be fully visible
		const rect = lightboxImage.getBoundingClientRect();
		if (rect.width <= window.innerWidth && rect.height <= window.innerHeight) {
			translateX = 0;
			translateY = 0;
		}

		let tfStr = `scale(${scale}) translate(${translateX}px, ${translateY}px)`;
		if (imageID && rot.hasOwnProperty(imageID)) tfStr = `rotate(${rot[imageID]}deg) ${tfStr}`;

		lightboxImage.style.transform = tfStr;
	};

	// a failed request may be due to a new index (server restarted, folder rescanned) or an expired login
	let stateCheck = null;
	const checkState = () => stateCheck ??= fetch(`/state?g=${gen}`)
		.then(r => { if (r.status == 410 || r.status == 401) location.reload(); })
		.catch(() => {})
		.finally(() => { stateCheck = null; });

	// vertical crop with fadeout; reads all heights before writing (a single layout)
	document.body.style.setProperty("--crop-h", `${maxHeight}px`);
	const fitTiles = imgs => {
		// img.naturalHeight may be incorrect for some payloads (like avif source)
		const crop = imgs.map(img => dFit && img.getBoundingClientRect().height > maxHeight);
		imgs.forEach((img, i) => img.parentNode.classList.toggle("crop", crop[i]));
	};

	// lazy-loading
	const loadImage = (entry, observer) => {
		const img = entry.target;
		const container = img.parentNode;
		const width = dWidth;
		const url = `/thumbnail/${gen}/${img.dataset.id}?w=${width}`;
		observer.unobserve(img);
		img.loadWidth = width;

		if (img.classList.contains("loaded")) { // larger one: replaces the current one once available
			const next = new Image();
			next.onload = () => { if (img.loadWidth == width) img.src = url; };
			next.src = url;
			return;
		}
		img.src = url;

		img.onload = () => {
			// pixelartify vsmall images
			img.style.imageRendering = img.naturalWidth * 3 < dWidth ? 'crisp-edges' : '';
			img.style.opacity = 1;
			img.classList.add("loaded");
			container.style.minHeight = '0px';
			fitTiles([img]);
		}

		// no thumbnail (such as an unsupported variant): placeholder with the file name instead of the loading tile;
		// the name is drawn via css (attr), so find in page only matches the hidden span.name as for every tile
		img.onerror = () => {
			checkState();
			if (img.hidden) return;
			const label = document.createElement("div");
			label.className = "failed";
			label.dataset.name = img.title;
			img.hidden = true;
			container.style.minHeight = '0px';
			container.insertBefore(label, img);
		}
	};

	const observer = new IntersectionObserver((entries, observer) => {
		entries.forEach(entry => {
			if (entry.isIntersecting) {
				loadImage(entry, observer);
			}
		});
	}, {
		rootMargin: '100px 0px', // load before the image reaches the viewport
		threshold: 0.1           // trigger when 10% of the image is in the viewport
	});

	const openLightbox = (img) => {
		const showNewImage = () => {
			lightboxImage.style.transition = 'none';
			lightboxImage.style.opacity = 0;

			lightboxImage.removeAttribute('src');
			lightboxImage.dataset.id = img.dataset.id;

			lightbox.style.display = 'flex';
			transform(true, img.dataset.id);

			void lightboxImage.offsetWidth; // force re-flow
			lightboxImage.src = `/image/${gen}/${img.dataset.id}?preset=${settings.get("preset")}${(img.dataset.ct == "raw" ? "&retry=1" : "")}`;

			requestAnimationFrame(() => {
				lightboxImage.style.transition = "";
				lightboxImage.style.opacity = 1;
			});
		};

		if (lightbox.style.display !== 'flex' || window.getComputedStyle(lightboxImage).opacity == 0) {
			showNewImage();
			return;
		}
		lightboxImage.style.opacity = 0;

		lightboxImage.addEventListener('transitionend', function handler() {
			lightboxImage.removeEventListener('transitionend', handler);
			showNewImage();
		}, { once: true });
	};

	// lightbox across a page boundary, where a thumbnail group (folder) continues on the adjacent page
	const flexLists = document.querySelectorAll("ul.flex");
	const pageTurn = (el, next) => {
		const ul = el.parentElement;
		if (next && document.body.dataset.contNext == "true" && ul === flexLists[flexLists.length - 1]) {
			location.assign(`?page=${page + 1}&lb=first`);
		} else if (!next && document.body.dataset.contPrev == "true" && ul === flexLists[0]) {
			location.assign(`?page=${page - 1}&lb=last`);
		}
	};

	// arrow right / left: next / previous page (pager links); not while the lightbox or menu takes the keys
	document.addEventListener("keydown", ev => {
		const rel = { ArrowRight: "next", ArrowLeft: "previous" }[ev.key];
		if (!rel || ev.defaultPrevented || ev.ctrlKey || ev.altKey || ev.metaKey) return;
		if (lightbox.style.display === "flex" || ev.target.closest?.("input, textarea, select")) return;
		if (document.getElementById("menuPanel").classList.contains("open")) return;

		const link = document.querySelector(`nav.pager a[title="${rel}"]`);
		if (link) {
			ev.preventDefault();
			location.assign(link.href);
		}
	});

	lightboxImage.onload = () => {
		void lightboxImage.offsetHeight; // force re-flow
	};

	lightboxImage.onerror = () => {
		// implements a one-time retry, forcing server-side decode
		if (lightboxImage.src.includes("retry=1")) {
			checkState();
			return;
		}
		lightboxImage.src = `/image/${gen}/${lightboxImage.dataset.id}?preset=${settings.get("preset")}&retry=1`;
	};

	// closes the lightbox; focus moves to the tile of the image shown last (keyboard navigation continues there)
	const closeLightbox = () => {
		lightbox.style.display = 'none';
		const tile = document.querySelector(`ul.flex li img[data-id='${lightboxImage.dataset.id}']`)?.parentElement;
		if (tile) {
			tile.focus({ preventScroll: true });
			tile.scrollIntoView({ block: "nearest" });
		}
	};

	// attach handlers
	// lightbox -> new tab
	document.getElementById("lightboxImage").addEventListener("click", e => {
		window.open(e.target.src, "_blank");
		closeLightbox();
	});

	// lazy-loading
	images.forEach(img => observer.observe(img));

	// thumbnails: one handler each for all tiles
	// click a tile -> lightbox
	document.addEventListener("click", ev => {
		const tile = ev.target.closest("ul.flex li");
		if (!tile) return;
		ev.preventDefault();
		openLightbox(tile.querySelector("img"));
	});

	// right-click a thumbnail (or the context menu key on a focused tile) -> open in native app
	document.addEventListener("contextmenu", ev => {
		const img = ev.target.closest?.("ul.flex li")?.querySelector("img");
		if (!img) return;
		ev.preventDefault();
		fetch("/context/", {
			method: "POST",
			headers: {"Content-Type": "application/json"},
			body: JSON.stringify({gen, id: parseInt(img.dataset.id, 10)})
		})
		.then(response => {
			if (!response.ok) { checkState(); throw new Error(response.statusText); }
			return response.json();
		})
		.catch(error => {
			console.error("Context open -> Error:", error);
		});
	});

	lightboxClose.addEventListener('click', closeLightbox);

	lightbox.addEventListener('click', ev => {
		if (ev.target === lightbox) closeLightbox();
	});

	// lighbox keys
	document.addEventListener("keydown", ev => {
		if (lightbox.style.display !== 'flex') return;

		const el = document.querySelector(`ul.flex li img[data-id='${lightboxImage.dataset.id}']`).parentElement;
		if (!el) return;

		let nextListItem;

		switch (true) {
			case ev.key === "ArrowRight":
				ev.preventDefault();
				nextListItem = el.nextElementSibling;
				if (!nextListItem) pageTurn(el, true);
				break;
			case ev.key === "ArrowLeft":
				ev.preventDefault();
				nextListItem = el.previousElementSibling;
				if (!nextListItem) pageTurn(el, false);
				break;
			case ev.key === "l":
			case ev.key === "r":
				ev.preventDefault();
				let deg = tfGetDegrees(rot[lightboxImage.dataset.id] ? rot[lightboxImage.dataset.id] : 0, ev.key);
				rot[lightboxImage.dataset.id] = deg;
				transform(true, lightboxImage.dataset.id);
				break;
			case /^F\d{1,2}$/.test(ev.key):
				break;
			case ev.key === "+":
				ev.preventDefault();
				scale = Math.min(scale + scaleStep, maxScale);
				transform(false, lightboxImage.dataset.id);
				break;
			case ev.key === "-":
				ev.preventDefault();
				scale = Math.max(scale - scaleStep, minScale);
				transform(false, lightboxImage.dataset.id);
				break;
			default:
				ev.preventDefault();
				closeLightbox();
				return;
		}

		if (nextListItem) {
			openLightbox(nextListItem.querySelector("img"));
		}
	});

	// Enter / Space on a focused tile -> lightbox (registered after the lightbox keys, which handle the key while open)
	document.addEventListener("keydown", ev => {
		if (ev.defaultPrevented || (ev.key !== "Enter" && ev.key !== " ")) return;
		if (ev.target.matches?.("ul.flex li")) {
			ev.preventDefault();
			openLightbox(ev.target.querySelector("img"));
		}
	});

	// zoom
	lightbox.addEventListener("wheel", ev => {
		ev.preventDefault();
		if (ev.deltaY < 0) {
			scale = Math.min(scale + scaleStep, maxScale);
		} else {
			scale = Math.max(scale - scaleStep, minScale);
		}
		transform(false, lightboxImage.dataset.id);
	});

	// touch device
	lightbox.addEventListener("touchstart", ev => {
		if (lightbox.style.display !== "flex") return;

		if (ev.touches.length === 1) {
			if (scale > 1) {
				isPanning = true;
				lastTouchX = ev.touches[0].clientX;
				lastTouchY = ev.touches[0].clientY;
			} else { // swipe nav
				lastTouchX = ev.touches[0].screenX;
			}
		} else {
			isPanning = false; // multi-touch
		}
	});

	lightbox.addEventListener("touchmove", ev => {
		if (lightbox.style.display !== "flex") return;
		ev.preventDefault();

		if (ev.touches.length === 1 && isPanning) {
			ev.preventDefault();
			const touch = ev.touches[0];
			const dx = touch.clientX - lastTouchX;
			const dy = touch.clientY - lastTouchY;

			translateX += dx;
			translateY += dy;

			transform(false, lightboxImage.dataset.id);
			lastTouchX = touch.clientX;
			lastTouchY = touch.clientY;

		} else if (ev.touches.length === 2) { // pinch zoom
			ev.preventDefault();
			const [t1, t2] = ev.touches;
			const dx = t2.clientX - t1.clientX;
			const dy = t2.clientY - t1.clientY;
			const dist = Math.sqrt(dx * dx + dy * dy);

			if (!pinchStartDist) {
				pinchStartDist = dist;
				return;
			}

			const scaleChange = dist / pinchStartDist;
			scale = Math.min(Math.max(scale * scaleChange, minScale), maxScale);

			transform(false, lightboxImage.dataset.id);
			pinchStartDist = dist;
		}
	}, { passive: false });

	lightbox.addEventListener("touchend", ev => {
		if (scale <= 1 && ev.changedTouches.length === 1) { // swipe nav
			const touchEndX = ev.changedTouches[0].screenX;
			const diffX = touchEndX - lastTouchX;
			if (Math.abs(diffX) >= swipeThreshold) {
				const key = diffX < 0 ? "ArrowRight" : "ArrowLeft";
				document.dispatchEvent(new KeyboardEvent("keydown", { key }));
			}
		}
		// reset pan & pinch states
		if (ev.touches.length === 0) {
			isPanning = false;
			pinchStartDist = 0;
		} else if (ev.touches.length === 1 && scale > 1) {
			lastTouchX = ev.touches[0].clientX;
			lastTouchY = ev.touches[0].clientY;
			isPanning = true;
		}
	});

	// pan (with rotation support)
	lightbox.addEventListener("mousemove", e => {
		if (lightbox.style.display !== "flex") return;
		if (!lightboxImage.src) return;

		const rect = lightboxImage.getBoundingClientRect();
		if (rect.width <= window.innerWidth && rect.height <= window.innerHeight) return;

		if (lastMouseX && lastMouseY) {
			const dx = e.clientX - lastMouseX;
			const dy = e.clientY - lastMouseY;

			const deg = rot[lightboxImage.dataset.id] || 0;
			const rad = deg * Math.PI / 180;
			const cos = Math.cos(rad);
			const sin = Math.sin(rad);

			// apply rotation transform to movement
			const dxRot = dx * cos + dy * sin;
			const dyRot = -dx * sin + dy * cos;

			translateX -= dxRot;
			translateY -= dyRot;

			// containment correction for 90° / 270°
			let maxX, maxY;
			if (Math.abs((deg % 180 + 180) % 180 - 90) < 1e-3) {
				// rotated 90° or 270° -> swap width/height limits
				maxX = Math.max(0, (rect.height - window.innerWidth) / 2);
				maxY = Math.max(0, (rect.width - window.innerHeight) / 2);
			} else {
				maxX = Math.max(0, (rect.width - window.innerWidth) / 2);
				maxY = Math.max(0, (rect.height - window.innerHeight) / 2);
			}

			translateX = Math.max(-maxX, Math.min(maxX, translateX));
			translateY = Math.max(-maxY, Math.min(maxY, translateY));

			transform(false, lightboxImage.dataset.id);
		}

		lastMouseX = e.clientX;
		lastMouseY = e.clientY;
	});

	lightbox.addEventListener("mouseleave", () => {
		lastMouseX = 0;
		lastMouseY = 0;
	});

	// arrived via pageTurn(): open the first / last item of this page
	const params = new URLSearchParams(location.search);
	const lb = params.get("lb");
	if (lb) {
		params.delete("lb");
		history.replaceState(null, "", `?${params}${location.hash}`);
		const img = lb == "last" ? images[images.length - 1] : images[0];
		if (img) {
			img.parentNode.scrollIntoView({ block: "center" });
			openLightbox(img);
		}
	}

	// arrived via the settings panel: keep the place (item or folder id)
	const at = params.get("at");
	if (at) {
		history.replaceState(null, "", `?page=${page}`);
		const el = document.querySelector(`ul.flex li img[data-id='${CSS.escape(at)}']`)?.parentNode || document.getElementById(at);
		if (el) el.scrollIntoView({ block: "start" });
	}

	document.getElementById("btn-mode").addEventListener("click", e => {
		let result = document.body.classList.toggle("light");
		localStorage.scheme = result ? "light" : "dark";
	});

	// find in page: item names are hidden="until-found"; the browser reveals a matching name (and scrolls to it),
	// shown as a label on its tile until the next match or user interaction
	if ("onbeforematch" in document.body) {
		let foundItem = null;

		const hideFound = () => {
			if (!foundItem) return;
			foundItem.classList.remove("found");
			foundItem.querySelector("span.name").setAttribute("hidden", "until-found");
			foundItem = null;
		};

		document.addEventListener("beforematch", ev => {
			const item = ev.target.closest("ul.flex li");
			if (!item) return;
			if (item !== foundItem) hideFound();
			foundItem = item;
			item.classList.add("found");
		});

		// not on scroll: the browser scrolls to the match itself
		document.addEventListener("pointerdown", hideFound);
		document.addEventListener("wheel", hideFound, { passive: true });
		document.addEventListener("touchstart", hideFound, { passive: true });
	} else {
		document.querySelectorAll("span.name[hidden]").forEach(name => name.removeAttribute("hidden"));
		document.body.classList.add("names-legacy");
	}

	// settings panel: changes apply to this device (cookie), refer to settings.go
	const setBtn = document.getElementById("setBtn");
	const setPanel = document.getElementById("setPanel");
	const setStatus = document.getElementById("setStatus");
	const field = setPanel.elements;
	const cookieName = document.body.dataset.cookie;

	const showSettings = open => {
		setPanel.hidden = !open;
		setBtn.textContent = open ? "✖" : "⚙\uFE0E";
		setBtn.setAttribute("aria-expanded", open);
		setStatus.value = "";
	};

	const own = () => new URLSearchParams(document.cookie.split("; ").find(c => c.startsWith(cookieName + "="))?.slice(cookieName.length + 1));
	const saveOwn = q => {
		document.cookie = `${cookieName}=${q}; path=/; samesite=lax; max-age=${q.size ? 34560000 : 0}`;
	};
	const change = values => {
		const q = own();
		for (const [k, v] of Object.entries(values)) {
			settings.set(k, v);
			q.set(k, v);
		}
		saveOwn(q);
	};

	// reloads with the panel open; at: item or folder to return to, else the first page
	const reload = at => {
		sessionStorage.setItem("settings", "open");
		location.replace(at ? `?at=${at}` : "?page=1");
	};
	const firstVisible = () => [...images].find(img => img.parentNode.getBoundingClientRect().bottom > 0);
	const currentItem = () => window.scrollY > 0 || page > 1 ? firstVisible()?.dataset.id : null;
	const currentFolder = () => {
		if (window.scrollY == 0 && page == 1) return null;
		const dirs = [...document.querySelectorAll(".dir-container")];
		return (dirs.findLast(d => d.getBoundingClientRect().top <= 60) || dirs[0])?.dataset.dir;
	};

	field.w.max = Math.max(field.w.max, dWidth);
	field.w.value = dWidth;
	const paintRange = () => field.w.style.setProperty("--pos", `${100 * (field.w.value - field.w.min) / (field.w.max - field.w.min)}%`);
	paintRange();
	document.getElementById("setWidth").value = dWidth;
	for (const name of ["sort", "preset", "ps"]) field[name].value = settings.get(name);
	for (const name of ["fit", "f", "lsd", "cd"]) field[name].checked = settings.get(name) == "true";
	field.lsd.disabled = field.f.checked;
	document.getElementById("setShuffle").hidden = field.sort.value != "sh";

	// width: scales the grid at once, thumbnails that became too small are requested on release
	let dragItem = null;
	field.w.addEventListener("input", () => {
		if (!dragItem) {
			dragItem = window.scrollY > 0 && firstVisible()?.parentNode || document.body;
			document.documentElement.style.overflowAnchor = "none";
		}
		const top = dragItem.getBoundingClientRect().top;
		document.documentElement.style.setProperty("--tile-w", `${field.w.value}px`);
		document.getElementById("setWidth").value = field.w.value;
		paintRange();
		if (dragItem !== document.body) window.scrollBy({ top: dragItem.getBoundingClientRect().top - top, behavior: "instant" });
	});

	const applyTiles = () => {
		const loaded = [...images].filter(img => img.classList.contains("loaded"));
		fitTiles(loaded);
		loaded.forEach(img => { if (img.loadWidth < dWidth) observer.observe(img); });
	};

	setPanel.addEventListener("change", ev => {
		const el = ev.target;
		setStatus.value = "";
		switch (el.name) {
			case "w":
				dWidth = parseInt(el.value, 10);
				change({ w: el.value });
				applyTiles();
				dragItem = null;
				document.documentElement.style.overflowAnchor = "";
				break;
			case "fit":
				dFit = el.checked;
				change({ fit: el.checked });
				applyTiles();
				break;
			case "preset":
				change({ preset: el.value });
				break;
			case "sort": {
				// folders keep their place, their files don't
				const at = settings.get("f") == "true" ? null : currentFolder();
				change({ sort: el.value, seed: newSeed() });
				reload(at);
				break;
			}
			case "ps":
				if (!el.checkValidity() && !el.validity.stepMismatch || el.value === "") {
					el.value = settings.get("ps");
					break;
				}
				// fallthrough
			default: {
				const at = currentItem();
				change({ [el.name]: el.type == "checkbox" ? el.checked : parseInt(el.value, 10) });
				reload(at);
			}
		}
	});
	setPanel.addEventListener("submit", ev => ev.preventDefault());

	const newSeed = () => 1 + Math.floor(Math.random() * 0xffffffff);
	document.getElementById("setShuffle").addEventListener("click", () => {
		const at = settings.get("f") == "true" ? null : currentFolder();
		change({ seed: newSeed() });
		reload(at);
	});

	document.getElementById("setReset").addEventListener("click", () => {
		const at = currentItem();
		saveOwn(new URLSearchParams());
		reload(at);
	});

	const post = async (url, body, busy) => {
		setStatus.value = busy;
		try {
			const res = await fetch(url, { method: "POST", body });
			if (res.ok) return true;
			if (res.status == 401) location.reload();
			setStatus.value = await res.text();
		} catch {
			setStatus.value = "Server not reachable";
		}
		return false;
	};

	document.getElementById("setSave").addEventListener("click", async () => {
		if (!await post("/settings", settings, "Saving...")) return;
		// follows the defaults from now on, except for the shuffle order
		const q = new URLSearchParams();
		if (settings.get("sort") == "sh" && own().has("seed")) q.set("seed", own().get("seed"));
		saveOwn(q);
		setStatus.value = setFolder.hidden ? "Settings saved" : "Settings saved (default folder unchanged)";
	});

	// saved at once, and only the folder
	const setFolder = document.getElementById("setFolder");
	setFolder.addEventListener("click", async () => {
		if (!await post("/settings", new URLSearchParams({ folder: true }), "Saving...")) return;
		setFolder.hidden = true;
		setStatus.value = `Default folder saved: ${setFolder.title}`;
	});

	document.getElementById("setRescan").addEventListener("click", async () => {
		if (!await post("/rescan", null, "Indexing...")) return;
		sessionStorage.setItem("settings", "open");
		location.replace(`?page=${page}`);
	});

	setBtn.addEventListener("click", () => showSettings(setPanel.hidden));
	document.addEventListener("pointerdown", ev => {
		if (!setPanel.hidden && !ev.target.closest("#setPanel, #setBtn")) showSettings(false);
	});
	document.addEventListener("keydown", ev => {
		if (ev.defaultPrevented || ev.ctrlKey || ev.altKey || ev.metaKey || lightbox.style.display === "flex") return;
		if (ev.key === "Escape" && !setPanel.hidden) {
			ev.preventDefault();
			showSettings(false);
			setBtn.focus();
		} else if (ev.key === "s" && !ev.target.closest?.("input:not([type=checkbox], [type=range], [type=radio]), textarea, select")) {
			ev.preventDefault();
			showSettings(setPanel.hidden);
			if (!setPanel.hidden) field.w.focus();
		}
	});
	if (sessionStorage.getItem("settings")) {
		sessionStorage.removeItem("settings");
		showSettings(true);
	}

	// menu (folder navigation)
	const menuBtn = document.getElementById("menuBtn");
	const menuPanel = document.getElementById("menuPanel");
	const menuOverlay = document.getElementById("menuOverlay");
	const menuFilter = document.getElementById("menuFilter");
	const menuList = document.getElementById("menuList");
	// folder headings on this page (a folder continued from the previous page repeats its heading)
	const headings = [...document.querySelectorAll(".dir-container")];

	if (!menuBtn.classList.contains("hidden") && headings.length) {
		let entries = null; // folder index of all pages (/dirs), fetched and built on first open
		let entryById = null;
		let building = null;
		let activeEntry = null;

		const build = async () => {
			const res = await fetch(`/dirs?g=${gen}`);
			if (!res.ok) { building = null; checkState(); return; }
			const dirs = await res.json();
			const root = document.body.dataset.root;

			entries = dirs.map((dir, i) => {
				const full = dir.path;
				const rel = !full.startsWith(root) ? "" : full.slice(root.length).replace(/^[\\/]+/, "");
				const leaf = (rel || full).split(/[\\/]/).filter(Boolean).pop() || full;
				const parent = rel ? rel.slice(0, rel.length - leaf.length) : "";
				const count = dir.count;

				const item = document.createElement("li");
				item.title = full;
				item.dataset.i = i;
				const name = document.createElement("span");
				name.className = "dir-path";
				if (parent) {
					const p = document.createElement("span");
					p.className = "dir-parent";
					p.textContent = parent;
					name.append(p);
				}
				name.append(leaf);
				const cnt = document.createElement("span");
				cnt.className = "dir-count";
				cnt.textContent = count || "";
				if (!count) item.classList.add("empty");
				item.append(name, cnt);
				menuList.append(item);

				return { id: dir.id, page: dir.page, item, text: (rel || leaf).toLowerCase() };
			});
			entryById = new Map(entries.map(e => [e.id, e]));
		};

		const isOpen = () => menuPanel.classList.contains("open");

		const setActive = entry => {
			if (activeEntry) activeEntry.item.classList.remove("active");
			activeEntry = entry;
			if (entry) {
				entry.item.classList.add("active");
				entry.item.scrollIntoView({ block: "nearest" });
			}
		};

		// last dir heading on this page at or above the top of the viewport
		const currentEntry = () => {
			let cur = headings[0];
			for (const h of headings) {
				if (h.getBoundingClientRect().top > 60) break;
				cur = h;
			}
			return entryById.get(parseInt(cur.dataset.dir, 10)) || entries[0];
		};

		const applyFilter = () => {
			const q = menuFilter.value.trim().toLowerCase();
			let first = null;
			entries.forEach(e => {
				e.item.hidden = q != "" && !e.text.includes(q);
				if (!e.item.hidden && !first) first = e;
			});
			setActive(first);
		};

		const openMenu = async () => {
			if (!entries) await (building ??= build());
			if (!entries?.length || isOpen()) return;
			showSettings(false);
			const cur = currentEntry();
			entries.forEach(e => e.item.classList.toggle("current", e === cur));
			menuFilter.value = "";
			applyFilter();
			menuPanel.classList.add("open");
			menuOverlay.classList.add("open");
			menuBtn.setAttribute("aria-expanded", "true");
			menuBtn.textContent = "✖";
			setActive(cur);
			cur.item.scrollIntoView({ block: "center" });
			// no on-screen keyboard popping up on touch devices
			if (window.matchMedia("(pointer: fine)").matches) menuFilter.focus({ preventScroll: true });
		};

		const closeMenu = () => {
			menuPanel.classList.remove("open");
			menuOverlay.classList.remove("open");
			menuBtn.setAttribute("aria-expanded", "false");
			menuBtn.textContent = "☰";
			menuFilter.blur();
		};

		// instant jump (no smooth scrolling: only the target area loads its images); folders on another page via #id
		const jump = entry => {
			closeMenu();
			const dir = document.getElementById(entry.id);
			if (entry.page == page && dir) {
				dir.scrollIntoView({ block: "start" });
				// Tab continues from here (as after a jump to another page, via #id)
				dir.tabIndex = -1;
				dir.focus({ preventScroll: true });
			} else location.assign(`?page=${entry.page}#${entry.id}`);
		};

		menuBtn.addEventListener("click", () => isOpen() ? closeMenu() : openMenu());
		menuOverlay.addEventListener("click", closeMenu);
		menuFilter.addEventListener("input", applyFilter);
		menuList.addEventListener("click", ev => {
			const item = ev.target.closest("li");
			if (item) jump(entries[item.dataset.i]);
		});

		document.addEventListener("keydown", ev => {
			if (ev.defaultPrevented) return; // handled by lightbox

			if (!isOpen()) {
				if (ev.key === "m" && !ev.ctrlKey && !ev.altKey && !ev.metaKey && lightbox.style.display !== "flex") {
					ev.preventDefault();
					openMenu();
				}
				return;
			}

			switch (ev.key) {
				case "Escape":
					ev.preventDefault();
					closeMenu();
					break;
				case "ArrowDown":
				case "ArrowUp": {
					ev.preventDefault();
					const vis = entries.filter(e => !e.item.hidden);
					if (!vis.length) break;
					const i = vis.indexOf(activeEntry);
					setActive(vis[ev.key === "ArrowDown" ? Math.min(i + 1, vis.length - 1) : Math.max(i - 1, 0)]);
					break;
				}
				case "Enter":
					if (activeEntry && !activeEntry.item.hidden) {
						ev.preventDefault();
						jump(activeEntry);
					}
					break;
			}
		});
	}
});
