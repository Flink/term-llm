// Appended only to the script-enabled, opaque preview. Keep the document and
// its serialized SVG here: only a bounded PNG may cross back into chat.
(() => {
  document.currentScript.remove();
  if (parent === window) return;

  function viewportCopy() {
    // An inert document avoids running custom element constructors or changing
    // the live page. XML serialization alone loses form, scroll and canvas state.
    const inert = document.implementation.createHTMLDocument();
    const root = inert.importNode(document.documentElement, true);
    const live = document.documentElement.querySelectorAll('*');
    const copies = root.querySelectorAll('*');
    // Don't encode unbounded canvas backing stores into the intermediate SVG.
    let canvasPixels = 4000000;
    for (let i = 0; i < live.length; i++) {
      const node = live[i];
      const copy = copies[i];
      if (node.localName === 'script') {
        copy.remove();
        continue;
      }
      if (node instanceof HTMLInputElement) {
        copy.toggleAttribute('checked', node.checked);
        copy.setAttribute(
          'value',
          node.type === 'password' || node.type === 'file' ? '' : node.value,
        );
      } else if (node instanceof HTMLTextAreaElement) {
        copy.textContent = node.value;
      } else if (node instanceof HTMLOptionElement) {
        copy.toggleAttribute('selected', node.selected);
      } else if (node instanceof HTMLCanvasElement && node.width && node.height) {
        const rect = node.getBoundingClientRect();
        if (
          rect.bottom <= 0 ||
          rect.top >= innerHeight ||
          rect.right <= 0 ||
          rect.left >= innerWidth
        )
          continue;
        canvasPixels -= node.width * node.height;
        if (canvasPixels < 0) throw new Error('Canvas budget exceeded');
        const image = inert.createElement('img');
        image.src = node.toDataURL();
        const style = getComputedStyle(node);
        // The clone simulates scrolling with translations, which would move a
        // pinned canvas offscreen. Preserve its layout slot, but paint the bitmap
        // at its live viewport coordinates outside the translated subtree.
        if (style.position === 'sticky' || style.position === 'fixed') {
          copy.style.visibility = 'hidden';
          image.style.cssText = `position:fixed;left:${rect.left}px;top:${rect.top}px;width:${rect.width}px;height:${rect.height}px`;
          root.append(image);
        } else {
          image.style.cssText = copy.style.cssText;
          image.style.width = style.width;
          image.style.height = style.height;
          image.style.display = style.display;
          copy.replaceWith(image);
        }
      }
      // Nested scrollports retain their own clipping box. Move only the
      // contents; the root below offsets the page but not fixed headers.
      if (node !== document.scrollingElement && (node.scrollLeft || node.scrollTop)) {
        copy.style.setProperty('scrollbar-width', 'none', 'important');
        for (const child of copy.children) {
          child.style.setProperty(
            'translate',
            `${-node.scrollLeft}px ${-node.scrollTop}px`,
            'important',
          );
        }
      }
    }
    if (scrollX || scrollY) {
      root.style.position = 'relative';
      root.style.left = `${-scrollX}px`;
      root.style.top = `${-scrollY}px`;
    }
    return new XMLSerializer().serializeToString(root);
  }

  async function render({ maxWidth, maxHeight, maxBytes }) {
    const width = innerWidth;
    const height = innerHeight;
    if (!width || !height) return;
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}">
      <foreignObject width="${width}" height="${height}" style="overflow:visible">
        ${viewportCopy()}
      </foreignObject></svg>`;
    const image = new Image();
    image.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
    await image.decode();
    const canvas = document.createElement('canvas');
    const ctx = canvas.getContext('2d');
    // Shrink busy previews rather than sending an oversized reply. Never
    // allocate a backing canvas based on the document's scroll dimensions.
    let scale = Math.min(1, maxWidth / width, maxHeight / height);
    for (let attempt = 0; attempt < 4; attempt++, scale *= 0.75) {
      canvas.width = Math.max(1, Math.floor(width * scale));
      canvas.height = Math.max(1, Math.floor(height * scale));
      ctx.fillStyle = 'white';
      ctx.fillRect(0, 0, canvas.width, canvas.height);
      ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
      const blob = await new Promise((resolve) => canvas.toBlob(resolve));
      if (blob && blob.size <= maxBytes) return blob.arrayBuffer();
    }
  }

  addEventListener('message', async ({ source, origin, data }) => {
    if (
      source !== parent ||
      origin !== location.origin ||
      data?.type !== 'term-llm:render-viewport'
    )
      return;
    const { id, maxWidth, maxHeight, maxBytes } = data;
    if (
      typeof id !== 'string' ||
      !/^[a-f0-9]{32}$/.test(id) ||
      ![maxWidth, maxHeight, maxBytes].every((n) => Number.isSafeInteger(n) && n > 0) ||
      Math.max(maxWidth, maxHeight) > 1536 ||
      maxWidth * maxHeight > 1000000 ||
      maxBytes > 1048576
    )
      return;
    try {
      const png = await render(data);
      if (png)
        source.postMessage({ type: 'term-llm:frame-snapshot-response', id, png }, origin, [png]);
    } catch {
      // Unsupported or tainted content: let the host offer a screenshot.
    }
  });
})();
