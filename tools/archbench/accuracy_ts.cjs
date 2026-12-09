// Independent reference using the TypeScript parser and module resolver.
"use strict";
const fs = require("node:fs");
const path = require("node:path");
const [root, compiler] = process.argv.slice(2);
const ts = require(compiler);
if (ts.version !== "5.9.3") {
  throw new Error("Expected TypeScript 5.9.3");
}

const tracked = JSON.parse(fs.readFileSync(0, "utf8"));
const files = new Set(tracked.map(file => path.join(root, file)));
const source = /\.(?:[cm]?[jt]s|[jt]sx)$/;
const notes = new Set();
const packages = new Map();
const workspace = new Map();
const ambiguous = new Set();
const json = file => JSON.parse(fs.readFileSync(file, "utf8").replace(/^\uFEFF/, ""));
const rootManifest = path.join(root, "package.json");
const pnpmManifest = path.join(root, "pnpm-workspace.yaml");
const patterns = [];
if (files.has(rootManifest)) {
  const field = json(rootManifest).workspaces;
  patterns.push(...(Array.isArray(field) ? field : field?.packages || []));
}
if (files.has(pnpmManifest)) {
  const yaml = fs.readFileSync(pnpmManifest, "utf8");
  const lines = yaml.match(/^packages:\s*\n((?:[ \t]+[^\n]*\n?)*)/m)?.[1] || "";
  for (const line of lines.split("\n")) {
    const match = line.match(/^\s*-\s*['"]?([^'"#]+?)['"]?\s*(?:#.*)?$/);
    if (match) patterns.push(match[1]);
  }
}
const glob = pattern => new RegExp("^" + pattern.split("/").map(segment => {
  if (segment === "**") return ".*";
  return segment.split("*").map(s => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("[^/]*");
}).join("/") + "$");
const workspaceMatch = patterns.map(pattern => [pattern.startsWith("!"), glob(pattern.replace(/^!/, ""))]);
for (const file of tracked.filter(file => path.basename(file) === "package.json")) {
  const dir = path.dirname(file);
  if (!workspaceMatch.some(([negative, expression]) => !negative && expression.test(dir)) ||
      workspaceMatch.some(([negative, expression]) => negative && expression.test(dir))) continue;
  try {
    const manifest = json(path.join(root, file));
    if (!manifest.name) continue;
    if (workspace.has(manifest.name) || ambiguous.has(manifest.name)) {
      ambiguous.add(manifest.name);
      workspace.delete(manifest.name);
      notes.add("ambiguous workspace package name");
      continue;
    }
    workspace.set(manifest.name, path.join(root, dir));
  } catch (error) {
    notes.add(file + ": " + error.constructor.name);
  }
}
const dirs = new Set();
for (const file of files) {
  for (let dir = path.dirname(file); !dirs.has(dir); dir = path.dirname(dir)) dirs.add(dir);
}
function mapped(file) {
  file = path.resolve(file);
  const prefix = path.join(root, "node_modules") + path.sep;
  if (!file.startsWith(prefix)) return file;
  const sections = file.slice(prefix.length).split(path.sep);
  const name = sections.splice(0, sections[0].startsWith("@") ? 2 : 1).join("/");
  const dir = workspace.get(name);
  return dir ? path.join(dir, ...sections) : file;
}
const host = {
  fileExists: file => files.has(mapped(file)),
  readFile: file => files.has(mapped(file)) ? ts.sys.readFile(mapped(file)) : undefined,
  directoryExists: dir => dirs.has(mapped(dir)) ||
    dir === path.join(root, "node_modules") ||
    [...workspace.keys()].some(name => path.join(root, "node_modules", name.split("/")[0]) === dir),
  realpath: mapped,
  useCaseSensitiveFileNames: true,
  getCurrentDirectory: () => root,
  readDirectory: () => [],
  onUnRecoverableConfigFileDiagnostic: diagnostic => notes.add("tsconfig error " + diagnostic.code),
};
const defaults = {allowJs: true, moduleResolution: ts.ModuleResolutionKind.Node10,
                  module: ts.ModuleKind.CommonJS, resolveJsonModule: true};
const configs = new Map();
const directoryConfigs = new Map();
function config(dir) {
  if (directoryConfigs.has(dir)) return directoryConfigs.get(dir);
  const manifest = ["tsconfig.json", "jsconfig.json"].map(name => path.join(dir, name))
    .find(file => files.has(file));
  const key = manifest || (dir === root ? "" : config(path.dirname(dir)));
  directoryConfigs.set(dir, key);
  return key;
}
function packageType(dir) {
  if (packages.has(dir)) return packages.get(dir);
  const manifest = path.join(dir, "package.json");
  let result;
  if (files.has(manifest)) {
    try {
      result = json(manifest).type;
    } catch {
      notes.add(path.relative(root, manifest) + ": invalid package JSON");
    }
  } else if (dir !== root) {
    result = packageType(path.dirname(dir));
  }
  packages.set(dir, result);
  return result;
}
function settings(file) {
  const key = config(path.dirname(file));
  if (!configs.has(key)) {
    const parsed = key ? ts.getParsedCommandLineOfConfigFile(key, {}, host) : null;
    for (const error of parsed?.errors || []) {
      if (error.code !== 18003) notes.add(path.relative(root, key) + ": tsconfig error " + error.code);
    }
    const options = key ? {allowJs: true, ...parsed?.options} : defaults;
    const cache = ts.createModuleResolutionCache(root, val => val, options);
    configs.set(key, {options, cache});
  }
  return configs.get(key);
}
const sites = [];
for (const relative of tracked.filter(file => source.test(file))) {
  const file = path.join(root, relative);
  let tree;
  try {
    tree = ts.createSourceFile(file, fs.readFileSync(file, "utf8"), ts.ScriptTarget.Latest, true);
  } catch (error) {
    notes.add(relative + ": TypeScript parser threw " + error.constructor.name);
    continue;
  }
  const {options, cache} = settings(file);
  function resolve(literal, commonjs = false) {
    if (!literal || !ts.isStringLiteralLike(literal)) return;
    const explicitCJS = /\.c[jt]s$/.test(file);
    const esm = !explicitCJS && (/\.m[jt]s$/.test(file) || packageType(path.dirname(file)) === "module");
    const mode = commonjs || !esm ? ts.ModuleKind.CommonJS : ts.ModuleKind.ESNext;
    const resolution = ts.resolveModuleName(literal.text, file, options, host, cache, undefined, mode);
    const found = resolution.resolvedModule?.resolvedFileName;
    if (!found) return;
    const target = mapped(found);
    if (source.test(target) && files.has(target) && target !== file) {
      sites.push({file: relative, target: path.relative(root, target), spec: literal.text,
        line: tree.getLineAndCharacterOfPosition(literal.getStart(tree)).line + 1});
    }
  }
  const pending = [tree];
  while (pending.length) {
    const node = pending.pop();
    if (ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) resolve(node.moduleSpecifier);
    if (ts.isExternalModuleReference(node)) resolve(node.expression, true);
    if (ts.isImportTypeNode(node) && ts.isLiteralTypeNode(node.argument)) resolve(node.argument.literal);
    if (ts.isCallExpression(node)) {
      if (node.expression.kind === ts.SyntaxKind.ImportKeyword) resolve(node.arguments[0]);
      if (ts.isIdentifier(node.expression) && node.expression.text === "require") resolve(node.arguments[0], true);
    }
    ts.forEachChild(node, child => { pending.push(child); });
  }
}
process.stdout.write(JSON.stringify({sites, notes: [...notes].sort(),
  workspaces: [...workspace].map(([name, dir]) => [name, path.relative(root, dir)])}));
