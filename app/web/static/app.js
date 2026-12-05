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
