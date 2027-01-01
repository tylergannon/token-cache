(() => {
    // The CLI dumps only this acknowledgement and passage from the settled DOM.
    const marker = document.createElement("pre");
    marker.id = "FIXTURE_CAPTURE_ID";
    const finish = (result) => {
        marker.textContent = encodeURIComponent(result);
        document.documentElement.appendChild(marker);
        return true;
    };
    const hidden = (element, style) => {
        const box = element.getBoundingClientRect();
        const clipped = (style.clip !== "auto" || style.clipPath !== "none" || style.overflow === "hidden")
            && box.width <= 1 && box.height <= 1;
        return style.display === "none" || style.opacity === "0" || style.contentVisibility === "hidden" || clipped;
    };
    const mains = [...document.querySelectorAll('main, [role="main"]')].filter((main) => {
        const visibility = getComputedStyle(main).visibility;
        if (visibility === "hidden" || visibility === "collapse") return false;
        for (let element = main; element; element = element.parentElement) {
            if (hidden(element, getComputedStyle(element))) return false;
        }
        return true;
    });
    if (mains.length !== 1) return finish("main");
    const main = mains[0];
    if (main.closest('[aria-busy="true"]')) return finish("busy");
    const omitted = [];
    const transparent = [];
    for (const element of [main, ...main.querySelectorAll("*")]) {
        const style = getComputedStyle(element);
        if (element !== main && hidden(element, style)) {
            omitted.push([element, element.getAttribute("style")]);
        }
        const fill = style.webkitTextFillColor;
        const color = !fill || fill === "currentcolor" ? style.color : fill;
        if (color === "transparent" || (color.startsWith("rgba(") && /,\s*0\)$/.test(color)) || color.endsWith(" / 0)")) {
            for (const node of element.childNodes) {
                if (node.nodeType === Node.TEXT_NODE && node.data.trim()) transparent.push([node, node.data]);
            }
        }
    }
    // innerText keeps rendered line breaks. Remove additional unpainted text
    // for the synchronous read and restore the DOM before leaving the callback.
    let body;
    try {
        for (const [element] of omitted) element.style.setProperty("display", "none", "important");
        for (const [node] of transparent) node.data = "";
        body = main.innerText;
    } finally {
        for (const [node, text] of transparent) node.data = text;
        for (const [element, style] of omitted) {
            if (style === null) element.removeAttribute("style");
            else element.setAttribute("style", style);
        }
    }
    return finish(body.length > 1048576 ? "oversized" : "text:" + body);
})()
