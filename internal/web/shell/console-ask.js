// What an engine asks for, and the commands it runs, in the form a person reads
// them. It is loaded as console-marks.js is: as a plain script, and by import from
// modules.
//   consoleAsk.read(text)    {lead, command, whole, changes: [{file, rows}], rest}
//   consoleAsk.brief(text)   the question on one line
//   consoleAsk.show(text)    what stands under its first line, as elements
//   consoleAsk.bare(command) the command without the shell that is put around it
//   consoleAsk.title(text)   "Run ..." of a step, with the bare command
globalThis.consoleAsk = (() => {
  "use strict";
  const around = /^(?:\/[\w./-]*\/)?(?:bash|zsh|sh) +-l?c +/;

  // The one word that follows, as a shell reads it. Null when there is more than
  // one, or when the outer shell would put something else in its place: then
  // only the whole line says what runs.
  function word(text, cut) {
    let out = "", at = 0;
    while (at < text.length) {
      const c = text[at++];
      if (c === "'") {
        const end = text.indexOf("'", at);
        if (end < 0) return cut ? out + text.slice(at) : null;
        out += text.slice(at, end);
        at = end + 1;
      } else if (c === '"') {
        for (;;) {
          if (at >= text.length) return cut ? out : null;
          const d = text[at++];
          if (d === '"') break;
          if (d === "$" || d === "`") return null;
          if (d === "\\" && /["\\$`]/.test(text[at] || "")) out += text[at++];
          else out += d;
        }
      } else if (c === "\\") {
        if (at >= text.length) return null;
        out += text[at++];
      } else if (/[\w./:=@%+,…-]/.test(c)) out += c;
      else return null;
    }
    return out.trim() ? out : null;
  }

  function bare(command) {
    command = String(command ?? "");
    const shell = around.exec(command);
    return shell && word(command.slice(shell[0].length).trimEnd(), command.endsWith("…")) || command;
  }

  const title = text => /^Run /.test(text || "") ? "Run " + bare(text.slice(4)) : text || "";

  const signs = {"+": "add", "-": "del", " ": "same"};
  function changesOf(lines, files) {
    const out = [], near = path => files.find(f => path === f || path.endsWith("/" + f)) || path;
    const row = line => signs[line[0]] && (line[1] === " " || line.length === 1);
    // Several files bring their names on lines of their own.
    if (lines.length && (row(lines[0]) || !lines[0])) out.push({file: files.length === 1 ? files[0] : files.join(", "), rows: []});
    for (const line of lines) {
      if (/^… and \d+ more lines?$/.test(line) && out.length) out.at(-1).rows.push({kind: "more", text: line});
      else if (!line && out.length) out.at(-1).rows.push({kind: "same", text: ""});
      else if (row(line)) out.at(-1).rows.push({kind: signs[line[0]], text: line.slice(2)});
      else out.push({file: near(line), rows: []});
    }
    return out;
  }

  function read(text) {
    text = String(text ?? "");
    const at = text.indexOf("\n"), first = at < 0 ? text : text.slice(0, at), under = at < 0 ? "" : text.slice(at + 1);
    const out = {lead: text, command: "", whole: "", changes: [], rest: []};
    const wants = under && /^.+? wants to (.+):$/.exec(first);
    if (!wants) return out;
    out.lead = first.slice(0, -1);
    if (wants[1] === "run this command") {
      out.whole = under;
      out.command = bare(under);
    } else if (wants[1].startsWith("change ")) {
      const files = wants[1].slice(7).split(", ");
      out.changes = changesOf(under.split("\n"), files);
      if (files.length > 1) out.lead = out.lead.slice(0, -wants[1].length) + "change " + files.length + " files";
    } else out.rest = under.split("\n");
    return out;
  }

  function brief(text) {
    const {lead, command} = read(text), first = command.split("\n")[0];
    return lead + (command && ": " + first + (first === command ? "" : " …"));
  }

  function element(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text) node.textContent = text;
    return node;
  }

  // A command stands as a command. The line as the engine starts it is one press away.
  function commandOf({command, whole}) {
    const code = element("pre", "ck-command", command);
    if (whole === command) return [code];
    const all = element("button", "ck-whole", "Show the whole line");
    all.type = "button";
    all.setAttribute("aria-expanded", "false");
    all.onclick = () => {
      const open = all.getAttribute("aria-expanded") !== "true";
      all.setAttribute("aria-expanded", String(open));
      all.textContent = open ? "Show only the command" : "Show the whole line";
      code.textContent = open ? whole : command;
    };
    return [code, all];
  }

  // A change stands as in the changes of a task: the file, then its lines.
  function changeOf({file, rows}) {
    const box = element("div", "cd ck-change"), code = element("pre", "cd-code");
    box.append(element("b", "ck-file", file), code);
    for (const {kind, text} of rows) {
      const line = element("span", {add: "cd-add", del: "cd-del", more: "cd-meta"}[kind] || "", text + "\n");
      if (kind === "add" || kind === "del") line.setAttribute("data-s", kind === "add" ? "+" : "−");
      code.append(line);
    }
    return box;
  }

  function show(text) {
    const ask = typeof text === "string" ? read(text) : text;
    return [...(ask.command ? commandOf(ask) : []), ...ask.changes.map(changeOf), ...ask.rest.map(line => element("p", "", line))];
  }

  return Object.freeze({read, brief, show, bare, title});
})();
