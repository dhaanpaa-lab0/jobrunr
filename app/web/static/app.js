// Job Runner client script: small helpers around htmx and Alpine.

// Show server validation errors: handlers answer 4xx and retarget the response
// to #flash; htmx does not swap 4xx responses unless we allow it.
document.addEventListener('htmx:beforeSwap', (e) => {
  const xhr = e.detail.xhr
  if (xhr.status >= 400 && xhr.status < 500 && xhr.getResponseHeader('HX-Retarget')) {
    e.detail.shouldSwap = true
    e.detail.isError = false
  }
})

// Enable/disable the "Execute Immediate" button for the selected tool (sent by
// the server in an HX-Trigger header when a tool is chosen).
document.addEventListener('immediate-state', (e) => {
  const btn = document.getElementById('btn-immediate')
  if (!btn) return
  const off = !!(e.detail && e.detail.disabled)
  btn.disabled = off
  btn.title = off ? 'Immediate execution is disabled for this tool; use Execute to queue it' : ''
})

// Convert the local date/time picker to an RFC 3339 instant (the server has no
// idea of the browser's time zone) and keep the "at" and "in" inputs exclusive.
document.addEventListener('htmx:configRequest', (e) => {
  const form = e.detail.elt.closest && e.detail.elt.closest('form')
  const at = form && form.querySelector('[data-sched-at]')
  if (!at) return
  const d = at.value ? new Date(at.value) : null
  e.detail.parameters['run_at'] = d && !isNaN(d) ? d.toISOString() : ''
})
document.addEventListener('input', (e) => {
  const t = e.target
  if (!t.closest || !t.closest('form')) return
  const form = t.closest('form')
  if (t.matches('[data-sched-at]') && t.value) {
    form.querySelectorAll('[name=delay_hours],[name=delay_minutes]').forEach((i) => { i.value = '' })
  } else if (t.matches('[name=delay_hours],[name=delay_minutes]') && t.value) {
    const at = form.querySelector('[data-sched-at]')
    if (at) at.value = ''
  }
})

// Reset forms marked data-reset-on-success after a successful request.
document.addEventListener('htmx:afterRequest', (e) => {
  const el = e.detail.elt
  if (e.detail.successful && el.matches && el.matches('form[data-reset-on-success]')) el.reset()
})

// Render <time data-local datetime="..."> in the browser's locale and time zone.
function localizeTimes(root) {
  (root || document).querySelectorAll('time[data-local]').forEach((t) => {
    const d = new Date(t.getAttribute('datetime'))
    if (!isNaN(d)) t.textContent = d.toLocaleString()
  })
}
document.addEventListener('DOMContentLoaded', () => localizeTimes())
document.addEventListener('htmx:afterSettle', (e) => localizeTimes(e.target))

// Keep the newest output line in view while a job streams.
document.addEventListener('htmx:sseMessage', (e) => {
  const el = e.target
  if (el && el.classList && el.classList.contains('job-output')) {
    setTimeout(() => { el.scrollTop = el.scrollHeight }, 0)
  }
})

// Tab inserts two spaces in script editors instead of moving focus.
document.addEventListener('keydown', (e) => {
  const el = e.target
  if (e.key !== 'Tab' || e.shiftKey || !el.matches || !el.matches('textarea[data-tab-indent]')) return
  e.preventDefault()
  const a = el.selectionStart, b = el.selectionEnd
  el.value = el.value.slice(0, a) + '  ' + el.value.slice(b)
  el.selectionStart = el.selectionEnd = a + 2
  el.dispatchEvent(new Event('input', {bubbles: true})) // keep Alpine x-model in sync
})

// Tool file form state (command/script mode and parameter rows).
document.addEventListener('alpine:init', () => {
  Alpine.data('toolForm', () => ({
    mode: 'command',
    file: '',
    params: [],
    init() {
      const init = JSON.parse(this.$el.dataset.init || '{}')
      this.mode = init.mode || 'command'
      this.file = init.file || ''
      this.params = init.params || []
    },
    addParam() { this.params.push({name: '', label: '', options: '', type: '', driver: ''}) },
    removeParam(i) { this.params.splice(i, 1) },
  }))
})

// External editors: the Edit Script buttons (only rendered on direct localhost)
// send the script to a local editor through the server and put the result back.
;(function () {
  const config = () => {
    try { return JSON.parse(document.getElementById('ext-editor-config').textContent) } catch (_) { return null }
  }
  const csrfHeaders = () => {
    try { return JSON.parse(document.body.getAttribute('hx-headers') || '{}') } catch (_) { return {} }
  }
  const flash = (kind, msg) => {
    const box = document.getElementById('flash')
    if (!box) return
    const div = document.createElement('div')
    div.className = 'alert alert-' + kind
    div.textContent = msg
    box.replaceChildren(div)
  }
  const closeMenus = () => document.querySelectorAll('.ext-menu').forEach((m) => m.remove())

  function openMenu(group, cfg) {
    closeMenus()
    const menu = document.createElement('ul')
    menu.className = 'dropdown-menu show ext-menu'
    cfg.editors.forEach((ed) => {
      const li = document.createElement('li')
      const b = document.createElement('button')
      b.type = 'button'
      b.className = 'dropdown-item'
      b.dataset.extPick = ed.id
      b.textContent = ed.name + (ed.id === cfg.default ? ' (default)' : '')
      li.append(b)
      menu.append(li)
    })
    group.append(menu)
  }

  function openDialog(group, cfg) {
    const dlg = document.getElementById('ext-editor-dialog')
    if (!dlg) return
    const list = dlg.querySelector('[data-ext-dialog-list]')
    list.replaceChildren()
    if (!cfg.editors.length) {
      list.textContent = 'No editors are configured. Add one under Settings.'
    }
    cfg.editors.forEach((ed) => {
      const b = document.createElement('button')
      b.type = 'button'
      b.className = 'list-group-item list-group-item-action'
      b.dataset.extPick = ed.id
      b.textContent = ed.name + ' (' + ed.command + ')'
      list.append(b)
    })
    dlg._group = group
    dlg.showModal()
  }

  async function startEdit(group, editorID) {
    if (group.dataset.busy) return // one session per field at a time
    const cfg = config()
    if (!cfg) return
    const chosen = editorID || cfg.default
    if (!chosen) return openDialog(group, cfg)

    const q = (sel) => (sel ? document.querySelector(sel) : null)
    const fileInput = q(group.dataset.file)
    const fileName = fileInput ? fileInput.value.trim() : ''
    const area = q(group.dataset.target)
    const body = {editor: chosen}
    if (fileName) {
      body.kind = 'file'
      body.file = fileName
    } else if (group.hasAttribute('data-file-only') || !area) {
      return flash('danger', 'Enter a script file name first; it is created in the tools folder if it does not exist yet.')
    } else {
      const sel = q(group.dataset.langSelect)
      body.kind = 'inline'
      body.content = area.value
      body.lang = (sel && sel.value) || group.dataset.lang || ''
    }

    const btn = group.querySelector('[data-ext-run]')
    const label = btn.textContent
    group.dataset.busy = '1'
    btn.disabled = true
    btn.textContent = 'Editing…'
    if (body.kind === 'inline') area.readOnly = true // keep the page's copy from drifting while the editor is open
    try {
      const res = await fetch('/tools/edit-external', {
        method: 'POST',
        headers: Object.assign({'Content-Type': 'application/json', 'Accept': 'application/json'}, csrfHeaders()),
        body: JSON.stringify(body),
      })
      let data = {}
      try { data = await res.json() } catch (_) { /* not JSON */ }
      if (!res.ok) {
        flash('danger', data.error || ('The editor could not be opened (HTTP ' + res.status + ')'))
      } else if (body.kind === 'inline') {
        area.value = data.content
        area.dispatchEvent(new Event('input', {bubbles: true})) // keep Alpine/form state in sync
        flash('success', 'Script updated from the editor. Remember to save the form.')
      } else {
        flash('success', 'Edited ' + fileName + ' in the tools folder.')
      }
    } catch (err) {
      flash('danger', 'The editor request failed: ' + err)
    } finally {
      delete group.dataset.busy
      btn.disabled = false
      btn.textContent = label
      if (area) area.readOnly = false
    }
  }

  document.addEventListener('click', (e) => {
    const t = e.target
    if (!t.closest) return
    const pick = t.closest('[data-ext-pick]')
    if (pick) {
      const dlg = pick.closest('dialog')
      const group = dlg ? dlg._group : pick.closest('[data-ext-edit]')
      if (dlg) dlg.close()
      closeMenus()
      if (group) startEdit(group, pick.dataset.extPick)
      return
    }
    if (t.closest('[data-ext-dialog-cancel]')) return t.closest('dialog').close()
    const caret = t.closest('[data-ext-caret]')
    if (caret) {
      const group = caret.closest('[data-ext-edit]')
      const open = group.querySelector('.ext-menu')
      closeMenus()
      const cfg = config()
      if (!open && cfg) openMenu(group, cfg)
      return
    }
    const run = t.closest('[data-ext-run]')
    if (run) return startEdit(run.closest('[data-ext-edit]'), '')
    closeMenus()
  })
})()
