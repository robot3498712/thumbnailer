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

	const dWidth = document.body.dataset.width;
	const dFit = document.body.dataset.fit == "true";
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

	// lazy-loading
	const loadImage = (entry, observer) => {
		const img = entry.target;
		const container = img.parentNode;
		img.src = `/thumbnail/${img.dataset.id}`;

		img.onload = () => {
			if (img.naturalWidth * 3 < dWidth) { // pixelartify vsmall images
				img.style.imageRendering = 'crisp-edges';
			}
			img.style.opacity = 1;
			img.classList.add("loaded");
			container.style.minHeight = '0px';

			// implements vertical crop with fadeout
			// img.naturalHeight may be incorrect for some payloads (like avif source)
			if (dFit && img.getBoundingClientRect().height > maxHeight) {
				Object.assign(container.style, {
					height: `${maxHeight}px`,
					overflow: 'hidden',
					position: 'relative',
					WebkitMaskImage: 'linear-gradient(to bottom, black 50%, transparent 100%)',
					maskImage: 'linear-gradient(to bottom, black 50%, transparent 100%)'
				});
			}
		}
		observer.unobserve(entry.target);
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
			lightboxImage.src = `/image/${img.dataset.id}${(img.dataset.ct == "raw" ? "?retry=1" : "")}`;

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

	lightboxImage.onload = () => {
		void lightboxImage.offsetHeight; // force re-flow
	};

	lightboxImage.onerror = () => {
		// implements a one-time retry, forcing server-side decode
		if (lightboxImage.src.includes("retry=1")) {
			return;
		}
		lightboxImage.src = `/image/${lightboxImage.dataset.id}?retry=1`;
	};

	// attach handlers
	// lightbox -> new tab
	document.getElementById("lightboxImage").addEventListener("click", e => {
		window.open(e.target.src, "_blank");
		lightbox.style.display = 'none';
	});

    images.forEach(img => {
		// lazy-loading
		observer.observe(img);

		// lightbox
		img.parentNode.addEventListener('click', ev => {
			ev.preventDefault();
			openLightbox(img);
		});

		// right-click
        img.addEventListener("contextmenu", ev => {
			ev.preventDefault();
            fetch("/context/", {
                method: "POST",
                headers: {"Content-Type": "application/json"},
                body: JSON.stringify({id: parseInt(img.dataset.id, 10)})
            })
            .then(response => response.json())
            .catch(error => {
                console.error("Context open -> Error:", error);
            });
        });
    });

	lightboxClose.addEventListener('click', () => {
		lightbox.style.display = 'none';
	});

	lightbox.addEventListener('click', ev => {
		if (ev.target === lightbox) lightbox.style.display = 'none';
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
				break;
			case ev.key === "ArrowLeft":
				ev.preventDefault();
				nextListItem = el.previousElementSibling;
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
				lightbox.style.display = 'none';
				return;
		}

		if (nextListItem) {
			openLightbox(nextListItem.querySelector("img"));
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

	// menu (folder navigation)
	const menuBtn = document.getElementById("menuBtn");
	const menuPanel = document.getElementById("menuPanel");
	const menuOverlay = document.getElementById("menuOverlay");
	const menuFilter = document.getElementById("menuFilter");
	const menuList = document.getElementById("menuList");
	const dirs = [...document.querySelectorAll(".dir-container")];

	if (!menuBtn.classList.contains("hidden") && dirs.length) {
		const root = dirs[0].querySelector("span").textContent;
		let activeEntry = null;

		const entries = dirs.map((dir, i) => {
			const full = dir.querySelector("span").textContent;
			const rel = i == 0 || !full.startsWith(root) ? "" : full.slice(root.length).replace(/^[\\/]+/, "");
			const leaf = (rel || full).split(/[\\/]/).filter(Boolean).pop() || full;
			const parent = rel ? rel.slice(0, rel.length - leaf.length) : "";

			// items: files listed right after this dir (none if followed by another dir)
			const li = dir.closest("li");
			const ul = li.nextElementSibling ? null : li.parentElement.nextElementSibling;
			const count = ul && ul.classList.contains("flex") ? ul.children.length : 0;

			const item = document.createElement("li");
			item.title = full;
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

			const entry = { dir, item, text: (rel || leaf).toLowerCase() };
			item.addEventListener("click", () => jump(entry));
			return entry;
		});

		const isOpen = () => menuPanel.classList.contains("open");

		const setActive = entry => {
			if (activeEntry) activeEntry.item.classList.remove("active");
			activeEntry = entry;
			if (entry) {
				entry.item.classList.add("active");
				entry.item.scrollIntoView({ block: "nearest" });
			}
		};

		// last dir heading at or above the top of the viewport
		const currentEntry = () => {
			let cur = entries[0];
			for (const e of entries) {
				if (e.dir.getBoundingClientRect().top > 60) break;
				cur = e;
			}
			return cur;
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

		const openMenu = () => {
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

		// instant jump (no smooth scrolling: only the target area loads its images)
		const jump = entry => {
			closeMenu();
			entry.dir.scrollIntoView({ block: "start" });
		};

		menuBtn.addEventListener("click", () => isOpen() ? closeMenu() : openMenu());
		menuOverlay.addEventListener("click", closeMenu);
		menuFilter.addEventListener("input", applyFilter);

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
