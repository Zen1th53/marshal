// What an engine asks for, and the commands it runs, in the form a person reads
// them. It is loaded as console-marks.js is: as a plain script, and by import from
// modules.
//   consoleAsk.read(text, plan)  {lead, command, whole, changes: [{file, rows}], plan, cut, rest}
//   consoleAsk.brief(text)   the question on one line
//   consoleAsk.show(text)    what stands under its first line, as elements
//   consoleAsk.bare(command) the command without the shell that is put around it
//   consoleAsk.changed(text) the lines that a step changed, as elements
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

  // What the engines call their own tools, in words. The first is a step, the
  // second what stands after "wants to".
  const tools = {
    ExitPlanMode: ["Ask you to approve its plan", "ask you to approve its plan"], EnterPlanMode: ["Begin with a plan", "begin with a plan"],
    ToolSearch: ["Look for a tool", "look for a tool"], AskUserQuestion: ["Ask you a question", "ask you a question"],
    TodoWrite: ["Write down its steps", "write down its steps"], Terminal: ["Run a command", "run a command"], Bash: ["Run a command", "run a command"],
    BashOutput: ["Read what a command wrote", "read what a command wrote"], KillShell: ["Stop a command", "stop a command"], KillBash: ["Stop a command", "stop a command"],
    WebSearch: ["Search the web", "search the web"], WebFetch: ["Read a web page", "read a web page"],
    NotebookEdit: ["Change a notebook", "change a notebook"], MultiEdit: ["Change a file", "change a file"],
    Task: ["Give a piece of work to a helper", "give a piece of work to a helper"], Agent: ["Give a piece of work to a helper", "give a piece of work to a helper"],
    TaskOutput: ["Read what a helper found", "read what a helper found"], TaskStop: ["Stop a helper", "stop a helper"], Skill: ["Use one of its skills", "use one of its skills"],
    ListMcpResourcesTool: ["Look what its tools offer", "look what its tools offer"], ReadMcpResourceTool: ["Read from one of its tools", "read from one of its tools"],
    Glob: ["Look for files", "look for files"], Grep: ["Search in the files", "search in the files"]
  };
  // Marshal's own tools, as Antigravity calls them.
  const ours = {
    memory_recall: "Look in the memory", memory_remember: "Propose a memory", project_search: "Search the map", project_map: "Look at the map",
    project_overview: "Look at the whole map", project_map_check: "Check the map", project_map_history: "Look at earlier maps"
  };
  const own = name => Object.hasOwn(tools, name) ? tools[name] : null;
  // The engine keeps its plan in a folder of its own, which says nothing here.
  const planFile = /\/\.claude\/plans\/[^\s/]+\.md\b/;
  // So it is with all that Antigravity keeps for itself. The engine's steps have such
  // titles by now; those of conversations that were kept before have not.
  const kept = /^(\w+) (?:.*\/)?\.gemini\/antigravity[^/]*\/(.+)$/;
  function keeps(does, file) {
    if (/plan\.md$/.test(file)) return does === "Read" ? "Read the plan" : "Write down the plan";
    return does !== "Read" ? "Write a note of its own" : /^mcp\//.test(file) ? "Read how a tool is used" : "Read a note of its own";
  }

  function title(text) {
    text = String(text || "");
    if (planFile.test(text) && /^(?:Run|Read|Write|Create|Change|Edit) \S+$/.test(text)) return /^Read /.test(text) ? "Read its plan" : "Write its plan";
    if (/^Run /.test(text)) return "Run " + bare(text.slice(4));
    const keepsIt = kept.exec(text), tool = /^MCP Tool (\w+)$/.exec(text);
    if (keepsIt && /^(?:Read|Write|Create|Change|Edit|File)$/.test(keepsIt[1])) return keeps(keepsIt[1], keepsIt[2]);
    if (tool && Object.hasOwn(ours, tool[1])) return ours[tool[1]];
    return own(text)?.[0] || (text === "Approve Plan" ? tools.ExitPlanMode[0] : text);
  }

  // A plan can name the file in which the engine keeps it.
  const ownPlace = /[^\s`"'(]*\/\.(?:claude\/plans|gemini\/antigravity[^\s/]*)\/[^\s`"')]*[^\s`"').,:;]/g;

  // A plan that came on one line gets the lines back that its marks show.
  function unfold(plan) {
    plan = plan.trim();
    if (plan.includes("\n") || !/(?:^|\s)#{1,6} \S/.test(plan)) return plan;
    return plan.replace(/\s+(?=#{1,6} \S)/g, "\n\n")
      .replace(/^(#{1,6} (?:Context|Goal|Overview|Summary|Background|Approach|Plan|Steps?|Changes?|Files?(?: to change)?|Implementation|Tests?|Testing|Verification|Notes?|Risks?))\s+(?=\S)/gim, "$1\n")
      .replace(/([.:;)])\s+(?=(?:[-*]|\d{1,2}\.) \S)/g, "$1\n");
  }
  // The plan among what came with the question: "plan: ..." until its next name.
  function planOf(under) {
    const lines = under.split("\n"), at = lines.findIndex(l => /^plan: ?/.test(l));
    if (at < 0) return "";
    const end = lines.findIndex((l, i) => i > at && /^(?:planFilePath|allowedPrompts|[a-z]+(?:[A-Z][a-z]+)+): ?/.test(l));
    return lines.slice(at, end < 0 ? undefined : end).join("\n").replace(/^plan: ?/, "");
  }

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

  function read(text, plan) {
    text = String(text ?? "");
    const at = text.indexOf("\n"), first = at < 0 ? text : text.slice(0, at), under = at < 0 ? "" : text.slice(at + 1);
    const out = {lead: text, command: "", whole: "", changes: [], plan: "", cut: false, rest: []};
    const tool = /^(.+?) wants to (?:use )?(\w+):?$/.exec(first), words = tool && own(tool[2]);
    if (words) out.lead = tool[1] + " wants to " + words[1];
    if (plan || tool?.[2] === "ExitPlanMode") {
      if (tool?.[2] === "ExitPlanMode") out.lead = tool[1] + " asks you to approve its plan";
      else if (plan) out.lead = first.replace(/:$/, "");
      out.plan = unfold(plan || planOf(under)).replace(ownPlace, "its own notes");
      out.cut = !plan && out.plan.endsWith("…");
      return out;
    }
    const wants = under && /^.+? wants to (.+):$/.exec(first);
    if (!wants) return out;
    out.lead = words ? out.lead : first.slice(0, -1);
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
    const {lead, command, plan} = read(text), first = command.split("\n")[0];
    if (plan) return lead + ": " + plan.split("\n")[0].replace(/^#+ /, "");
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

  // A plan is read as the replies are: with its headings and lists.
  function planShown({plan, cut}) {
    const box = element("div", "pl-read ck-plan");
    const put = (host, tree) => {
      for (const piece of tree) {
        if (!piece.tag) { host.append(piece.text); continue; }
        const place = piece.copy, node = element(place ? "code" : piece.tag, place ? "rd-code" : piece.cls.replace(/\bct-/g, "rd-"), piece.text);
        if (piece.to) Object.assign(node, {target: "_blank", rel: "noopener noreferrer"}).setAttribute("href", piece.to);
        if (piece.children) put(node, piece.children);
        host.append(node);
      }
    };
    put(box, globalThis.consoleReading ? consoleReading(plan) : [{text: plan}]);
    return cut ? [box, element("p", "", "Only the beginning of the plan came here.")] : [box];
  }

  function show(text) {
    const ask = typeof text === "string" ? read(text) : text;
    return [...(ask.plan ? planShown(ask) : []), ...(ask.command ? commandOf(ask) : []), ...ask.changes.map(changeOf), ...ask.rest.map(line => element("p", "", line))];
  }

  const changed = text => changesOf(String(text).replace(/\n$/, "").split("\n"), []).map(changeOf);

  return Object.freeze({read, brief, show, changed, bare, title});
})();
