'use strict'
const $ = id => document.getElementById(id)
const buttons = [...document.querySelectorAll('[data-show]')]

function show(key) {
  for (const article of document.querySelectorAll('article')) article.classList.toggle('folded', article.id !== key)
  for (const b of buttons) b.setAttribute('aria-pressed', b.dataset.show === key)
}
for (const b of buttons) {
  b.addEventListener('click', () => show(b.dataset.show))
  // An SVG group has no keyboard behaviour of its own.
  if (b.tagName !== 'BUTTON') b.addEventListener('keydown', e => {
    if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); show(b.dataset.show) }
  })
}
for (const a of document.querySelectorAll('.markdown a')) { a.target = '_blank'; a.rel = 'noreferrer' }

function say(text, error) {
  const box = $('result')
  box.className = error ? 'error' : ''
  box.replaceChildren(document.createTextNode(text))
  box.hidden = false
  return box
}
function busy(on) { for (const b of document.querySelectorAll('.buttons button')) b.disabled = on }

async function post(path, body) {
  busy(true)
  try {
    const r = await fetch(path, {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body)})
    const answer = await r.json()
    if (!r.ok) throw new Error(answer.error)
    return answer
  } catch (e) {
    const gone = e instanceof TypeError
    say(gone ? 'The preview is closed. Ask your assistant to open it again.' : e.message, true)
    busy(false)
    return null
  }
}
function done() { $('foot').hidden = true; $('changes').hidden = true; $('result').focus() }

$('ask').addEventListener('click', () => { $('changes').hidden = false; $('note').focus(); $('foot').scrollIntoView({block: 'nearest'}) })
$('cancel').addEventListener('click', () => { $('changes').hidden = true; $('ask').focus() })
$('changes').addEventListener('submit', async e => {
  e.preventDefault()
  if (await post('changes', {note: $('note').value})) {
    say('Your assistant has your note. It opens a new preview when the blueprint is changed.')
    done()
  }
})
$('send').addEventListener('click', async () => {
  $('changes').hidden = true
  say('Creating the issues…')
  const answer = await post('send', {hash: document.body.dataset.hash, label: document.body.dataset.label})
  if (!answer) return
  const box = say('Sent. The factory takes over from here.')
  const list = document.createElement('ul')
  for (const i of answer.issues) {
    const li = document.createElement('li')
    const a = document.createElement('a')
    if (/^https:\/\//.test(i.url)) a.href = i.url
    a.target = '_blank'
    a.rel = 'noreferrer'
    a.textContent = '#' + i.number + ' ' + (i.id || 'parent')
    li.append(a)
    list.append(li)
  }
  box.append(list)
  done()
})
