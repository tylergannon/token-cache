((fallback) => {
    const hidden = (element, style) => {
        const box = element.getBoundingClientRect();
        const clipped = (style.clip !== "auto" || style.clipPath !== "none" || style.overflow === "hidden")
            && box.width <= 1 && box.height <= 1;
        return style.display === "none" || style.opacity === "0" || style.contentVisibility === "hidden" || clipped;
    };
    const visible = (element) => {
        const visibility = getComputedStyle(element).visibility;
        if (visibility === "hidden" || visibility === "collapse") return false;
        for (; element; element = element.parentElement) {
            if (hidden(element, getComputedStyle(element))) return false;
        }
        return true;
    };
    let root = document.body;
    if (!fallback) {
        const mains = [...document.querySelectorAll('main, [role="main"]')].filter(visible);
        if (mains.length !== 1) return { state: "empty" };
        root = mains[0];
    }
    const chrome = 'nav, [role="navigation"], [role="banner"], [role="contentinfo"], [role="menu"], [role="menubar"]';
    if (!root || !visible(root) || root.closest(chrome)) return { state: "empty" };
    if (root.closest('[aria-busy="true"]')) return { state: "busy" };
    const omitted = new Map();
    const transparent = [];
    for (const element of [root, ...root.querySelectorAll("*")]) {
        const style = getComputedStyle(element);
        const pageChrome = element.matches(chrome) || (fallback && element.matches("header, footer")
            && !element.closest('article, section, main, [role="main"]'));
        if (element !== root && (pageChrome || hidden(element, style))) {
            omitted.set(element, element.getAttribute("style"));
        }
        const fill = style.webkitTextFillColor;
        const color = !fill || fill === "currentcolor" ? style.color : fill;
        if (color === "transparent" || (color.startsWith("rgba(") && /,\s*0\)$/.test(color)) || color.endsWith(" / 0)")) {
            for (const node of element.childNodes) {
                if (node.nodeType === Node.TEXT_NODE && node.data.trim()) transparent.push([node, node.data]);
            }
        }
    }
    // Keep rendered line breaks and restore the DOM before leaving the read.
    const omit = (element) => {
        if (!omitted.has(element)) omitted.set(element, element.getAttribute("style"));
        element.style.setProperty("display", "none", "important");
    };
    try {
        for (const element of omitted.keys()) omit(element);
        for (const [node] of transparent) node.data = "";
        const text = root.innerText;
        if (text.length > 1048576) return { state: "oversized" };

        // Prose may contain inline links. Preserve them in the passage, but
        // require useful content beyond a page consisting of link labels.
        for (const link of root.querySelectorAll('a[href], [role="link"]')) omit(link);
        const unlinked = root.innerText;
        return unlinked === text ? { text } : { text, unlinked };
    } finally {
        for (const [node, text] of transparent) node.data = text;
        for (const [element, style] of omitted) {
            if (style === null) element.removeAttribute("style");
            else element.setAttribute("style", style);
        }
    }
})
