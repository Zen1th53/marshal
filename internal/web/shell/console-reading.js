// How the words of an engine are read, the same in every view: a tree of {text}
// and {tag, cls, text | children, to, copy}, from the Markdown such words use:
// code, bold, links, headings, lists, tables and quotations. Anything else stays as written. It is
// loaded as console-marks.js is: as a plain script, and by import from modules.
globalThis.consoleReading = (() => {
  "use strict";

  // Code ends at as many backticks as it began with.
  const codeOrBold = /(?<!`)(`+)(?!`)([^\n]*?[^`\n])\1(?!`)|\*\*(?=\S)((?:`[^`\n]+`|[^*\n`]|\*(?!\*))+?)(?<=\S)\*\*|(?<!!)\[((?:`[^`\n]+`|[^\[\]\n`])+)\]\((<[^<>\n]+>|(?:[^\s()]|\([^\s()]*\))+)(?:\s+"[^"\n]*")?\)/g;
  // What a link leads to: a Web address opens in a new tab. Anything else is a
  // place on the computer: its words are marked, and a press copies the path.
  function link(words, target) {
    if (target.startsWith("<")) target = target.slice(1, -1);
    if (/^https?:\/\/[^\s/]/i.test(target)) return {tag: "a", cls: "ct-link", to: target, children: words};
    if (/^[a-z][a-z\d+.-]+:/i.test(target) && !/^file:/i.test(target)) return null;
    let path = target.replace(/^file:\/\/(?:localhost)?/i, "");
    // Which lines are meant stands at the end, and is no part of the path.
    const lines = /#L(\d+)(?:C\d+)?(?:-L?(\d+)(?:C\d+)?)?$/.exec(path);
    if (lines) path = path.slice(0, lines.index);
    try { path = decodeURIComponent(path); } catch { /* It is no address, but a path with a percent sign. */ }
    // What an engine keeps in a folder of its own is nothing to go to.
    if (/\/\.gemini\/antigravity[^/]*\//.test(path)) return {tag: "span", cls: "", children: words};
    const [, from, to] = lines || [], said = words.map(function all(w) { return w.text ?? w.children.map(all).join(""); }).join("");
    const where = !from || new RegExp("(?:^|\\D)" + from + "(?:\\D|$)").test(said) ? "" : to && to !== from ? ", lines " + from + "–" + to : ", line " + from;
    return {tag: "button", cls: "ct-path", copy: path, children: where ? [...words, {text: where}] : words};
  }
  function inline(text) {
    const out = [];
    let from = 0;
    const plain = to => { if (to > from) out.push({text: text.slice(from, to)}); };
    for (const m of text.matchAll(codeOrBold)) {
      plain(m.index);
      const linked = m[4] && link(inline(m[4]), m[5]);
      if (linked) out.push(linked);
      else if (m[4]) out.push({text: m[0]});
      // One space on each side only keeps a backtick apart from the marks.
      else out.push(m[1] ? {tag: "code", cls: "ct-code", text: m[2].replace(/^ (.*\S.*) $/, "$1")} :
        {tag: "strong", cls: "", children: inline(m[3])});
      from = m.index + m[0].length;
    }
    plain(text.length);
    return out;
  }

  // The cells of a table row. A bar inside code or after a \ is text.
  function cells(line) {
    const out = [""];
    for (const [part] of line.trim().replace(/^\|/, "").matchAll(/`[^`]*`|\\\||[^]/g)) {
      if (part === "|") out.push("");
      else out[out.length - 1] += part === "\\|" ? "|" : part;
    }
    if (out.length > 1 && !out[out.length - 1].trim()) out.pop();
    return out.map(c => c.trim());
  }
  const item = /^([ \t]*)(?:[-+*]|(\d{1,9})[.)])[ \t]+(\S.*)$/;
  const rule = /^[ \t]*\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$/;

  const heading = /^ {0,3}(#{1,6})[ \t]+(\S.*?)(?:[ \t]+#+)?[ \t]*$/;

  // The opening line of a code block: its indent and its marks.
  const fence = /^([ \t]*)(`{3,}(?!.*`)|~{3,})/;

  // A line of a quotation, without its mark.
  const quoted = /^ {0,3}>[ \t]?(.*)$/, deepest = 4;

  function blocks(text, deep = 0) {
    const lines = text.replace(/^(?:[ \t]*\n)+/, "").split("\n"), out = [];
    let prose = [];
    // The line breaks next to a list or a table are its own margins.
    function flush(last) {
      if (out.length) while (prose.length && !prose[0].trim()) prose.shift();
      if (!last) while (prose.length && !prose[prose.length - 1].trim()) prose.pop();
      if (prose.length) out.push(...inline(prose.join("\n")));
      prose = [];
    }
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const open = fence.exec(line);
      if (open) {
        // Until its closing line, or to the end while the reply still grows.
        flush();
        const code = [], [, indent, marks] = open;
        while (++i < lines.length) {
          const end = lines[i].trim();
          if (end.length >= marks.length && end === marks[0].repeat(end.length)) break;
          let cut = 0;
          while (cut < indent.length && /[ \t]/.test(lines[i][cut] ?? "")) cut++;
          code.push(lines[i].slice(cut));
        }
        out.push({tag: "pre", cls: "ct-block", text: code.join("\n")});
        continue;
      }
      const head = heading.exec(line);
      if (head) {
        flush();
        out.push({tag: head[1].length < 3 ? "h3" : "h4", cls: "ct-head", children: inline(head[2])});
        continue;
      }
      if (deep < deepest && quoted.test(line)) {
        flush();
        const words = [];
        for (let next = quoted.exec(line); next; next = quoted.exec(lines[i + 1] ?? "")) {
          if (words.push(next[1]) > 1) i++;
        }
        const children = blocks(words.join("\n").trimEnd(), deep + 1);
        if (children.length) out.push({tag: "blockquote", cls: "ct-quote", children});
        continue;
      }
      const found = item.exec(line);
      if (found) {
        flush();
        const list = {tag: found[2] ? "ol" : "ul", cls: "ct-items", children: []};
        // Deeper items keep their place in the one list, set in by a step.
        for (let next = found; next; next = item.exec(lines[i + 1] ?? "")) {
          if (next !== found) i++;
          const depth = Math.min(3, Math.floor(next[1].replace(/\t/g, "  ").length / 2));
          let body = next[3];
          while (/^[ \t]+\S/.test(lines[i + 1] ?? "") && !item.test(lines[i + 1]) && !fence.test(lines[i + 1])) body += "\n" + lines[++i].trim();
          list.children.push({tag: "li", cls: depth ? "ct-in" + depth : "",
            children: [{tag: "span", cls: "ct-mark", text: next[2] ? next[2] + "." : "•"},
              {tag: "span", cls: "ct-item", children: inline(body)}]});
        }
        out.push(list);
        continue;
      }
      if (line.includes("|") && (lines[i + 1] ?? "").includes("|") && rule.test(lines[i + 1])) {
        const head = cells(line);
        if (head.length === cells(lines[i + 1]).length) {
          flush();
          const row = (tag, texts) => ({tag: "tr", cls: "",
            children: head.map((_, n) => ({tag, cls: "", children: inline(texts[n] || "")}))});
          const body = [];
          for (i++; (lines[i + 1] ?? "").includes("|"); i++) body.push(row("td", cells(lines[i + 1])));
          out.push({tag: "div", cls: "ct-table", children: [{tag: "table", cls: "", children: [
            {tag: "thead", cls: "", children: [row("th", head)]}, {tag: "tbody", cls: "", children: body}]}]});
          continue;
        }
      }
      prose.push(line);
    }
    flush(true);
    // CSS cannot see that text stands before or after a block.
    const first = out[0], last = out[out.length - 1];
    if (/^ct-(items|table|block|head|quote)/.test(first?.cls)) first.cls += " ct-first";
    if (/^ct-(items|table|block|head|quote)/.test(last?.cls)) last.cls += " ct-last";
    return out;
  }

  return text => blocks(text);
})();
