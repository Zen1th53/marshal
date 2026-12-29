// The compiler sees only the supplied files. No installed dependencies or plugins.
const ts = require(process.argv[2])
const path = require('node:path').posix
const files = new Map(Object.entries(JSON.parse(require('node:fs').readFileSync(0, 'utf8'))))
const packages = new Map()
for (const [file, text] of files) {
  if (path.basename(file) !== 'package.json') continue
  const name = ts.parseConfigFileTextToJson(file, text).config?.name
  if (name) packages.set(name, packages.has(name) ? null : path.dirname(file))
}

// Virtual workspace symlinks let the compiler apply package exports itself.
function real(file) {
  const match = /^\/node_modules\/((?:@[^/]+\/)?[^/]+)(.*)$/.exec(file)
  const dir = match && packages.get(match[1])
  return dir ? path.join(dir, match[2]) : file
}
const host = {
  fileExists: f => files.has(real(f)),
  readFile: f => files.get(real(f)),
  realpath: real,
  getCurrentDirectory: () => '/',
  useCaseSensitiveFileNames: true,
  readDirectory: () => [],
  onUnRecoverableConfigFileDiagnostic: d => { throw Error(d.messageText) }
}
const configs = new Map()
function options(file) {
  const dir = path.dirname(file)
  if (!configs.has(dir)) {
    const config = ['tsconfig.json', 'jsconfig.json'].map(n => path.join(dir, n)).find(host.fileExists)
    const opts = config ? ts.getParsedCommandLineOfConfigFile(config, {}, host).options
      : dir === '/' ? {} : options(dir)
    configs.set(dir, {moduleResolution: ts.ModuleResolutionKind.Bundler, ...opts, allowJs: true})
  }
  return configs.get(dir)
}

const source = /\.(?:[mc]?[jt]s|[jt]sx|vue|svelte)$/
const result = {}
for (const [file, text] of files) {
  if (!source.test(file) || file.endsWith('.min.js')) continue
  const imports = result[file.slice(1)] = []
  function add(start, spec, mode) {
    const line = text.slice(0, start).split('\n').length
    let target = ''
    if (spec) {
      const name = spec.split('?')[0]
      const resolved = ts.resolveModuleName(name, file, options(file), host, undefined, undefined, mode).resolvedModule
      if (resolved) target = real(resolved.resolvedFileName)
      // Component loaders expose explicit single-file component paths.
      else if (/^\.\.?\/.*\.(vue|svelte)$/.test(name)) target = path.resolve(path.dirname(file), name)
    }
    imports.push({line, spec, to: files.has(target) && source.test(target) && target !== file ? target.slice(1) : ''})
  }
  function parse(code, offset, kind) {
    const tree = ts.createSourceFile(file, code, ts.ScriptTarget.Latest, true, kind)
    function literal(expr) {
      if (ts.isStringLiteralLike(expr)) return expr.text
      if (ts.isBinaryExpression(expr) && expr.operatorToken.kind === ts.SyntaxKind.PlusToken) {
        const a = literal(expr.left), b = literal(expr.right)
        if (a !== null && b !== null) return a + b
      }
      return null
    }
    function specifier(arg) {
      if (!ts.isIdentifier(arg)) return literal(arg)
      let statement = arg.parent
      while (statement && !ts.isStatement(statement)) statement = statement.parent
      const list = statement?.parent?.statements
      const previous = list?.[list.indexOf(statement) - 1]
      if (!previous || !ts.isVariableStatement(previous)) return null
      const vars = previous.declarationList
      if (!(vars.flags & ts.NodeFlags.Const)) return null
      const decl = vars.declarations.find(d => ts.isIdentifier(d.name) && d.name.text === arg.text)
      return decl?.initializer ? literal(decl.initializer) : null
    }
    function visit(node) {
      let arg, mode = ts.ModuleKind.ESNext
      if (ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) arg = node.moduleSpecifier
      if (ts.isImportTypeNode(node)) arg = node.argument.literal
      if (ts.isExternalModuleReference(node)) {
        mode = ts.ModuleKind.CommonJS
        arg = node.expression
      }
      if (ts.isCallExpression(node)) {
        const expr = node.expression
        if (expr.kind === ts.SyntaxKind.ImportKeyword) arg = node.arguments[0]
        if (expr.getText(tree) === 'require' || expr.getText(tree) === 'require.resolve') {
          arg = node.arguments[0]
          mode = ts.ModuleKind.CommonJS
        }
      }
      if (arg) add(offset + node.getStart(tree), specifier(arg), mode)
      ts.forEachChild(node, visit)
    }
    visit(tree)
  }
  if (/\.(vue|svelte)$/.test(file)) {
    for (const m of text.matchAll(/<!--[\s\S]*?-->|<script\b([^>]*)>([\s\S]*?)<\/script\s*>/gi)) {
      if (m[1] === undefined) continue
      const src = /\bsrc=['"]([^'"]+)/.exec(m[1])
      if (src) add(m.index, src[1], ts.ModuleKind.ESNext)
      parse(m[2], m.index + m[0].indexOf('>') + 1, /lang=['"]tsx?['"]/.test(m[1]) ? ts.ScriptKind.TS : ts.ScriptKind.JS)
    }
  } else parse(text, 0)
}
process.stdout.write(JSON.stringify(result))
