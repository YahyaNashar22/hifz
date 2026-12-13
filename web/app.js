'use strict';

const $ = (selector, root = document) => root.querySelector(selector);
const $$ = (selector, root = document) => [...root.querySelectorAll(selector)];
const icons = {
  book: '<path d="M12 5v15M12 5C8 2 4 3 2 4v15c4-2 7-1 10 1 3-2 6-3 10-1V4c-2-1-6-2-10 1Z"/>',
  calendar: '<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M16 3v4M8 3v4M3 11h18M8 15h2m4 0h2m-8 3h2"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  users: '<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2m20 0v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75"/><circle cx="9" cy="7" r="4"/>',
  userPlus: '<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2m18-13v6m-3-3h6"/><circle cx="9" cy="7" r="4"/>',
  search: '<circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 4 4"/>',
  check: '<path d="m5 12 4 4L19 6"/>',
  checkCircle: '<circle cx="12" cy="12" r="9"/><path d="m8 12 3 3 5-6"/>',
  edit: '<path d="m15 5 4 4M4 20l4-1L20 7a2.8 2.8 0 0 0-4-4L4 15l-1 6Z"/>',
  close: '<path d="m6 6 12 12M6 18 18 6"/>',
  refresh: '<path d="M20 7v5h-5M4 17v-5h5"/><path d="M6 7a7 7 0 0 1 12-1l2 3M4 15l2 3a7 7 0 0 0 12-1"/>',
  settings: '<path d="M4 7h10m4 0h2M4 17h2m4 0h10"/><circle cx="16" cy="7" r="2"/><circle cx="8" cy="17" r="2"/>',
  download: '<path d="M12 3v12m-4-4 4 4 4-4M4 16v4h16v-4"/>',
};
const icon = name => `<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">${icons[name] || icons.book}</svg>`;
$$('[data-icon]').forEach(el => { el.innerHTML = icon(el.dataset.icon); });
const escapeHTML = value => String(value ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const labels = {upcoming: 'Upcoming', memorizing: 'Memorizing', memorized: 'Memorized'};
let data = {people: [], entries: [], events: [], surahs: []};
let selectedPerson = 0, view = 'journey', status = 'all', query = '', ready = false, pendingLoad = null;
let editingEntry = null, editingPerson = null, addAfterPerson = false, toastTimer;

const personByID = id => data.people.find(p => p.id === id);
const surahByID = id => data.surahs.find(s => s.number === id);
const selectedEntries = () => data.entries.filter(e => !selectedPerson || e.person_id === selectedPerson);
const initials = name => Array.from(name.trim())[0]?.toLocaleUpperCase() || '?';
const avatar = p => `<span class="avatar tint-${(p?.id || 0) % 4}" aria-hidden="true">${escapeHTML(initials(p?.name || '?'))}</span>`;
const localDay = (d = new Date()) => `${d.getFullYear()}-${String(d.getMonth()+1).padStart(2,'0')}-${String(d.getDate()).padStart(2,'0')}`;
const parseDay = day => new Date(`${day}T12:00:00`);
const shortDate = day => parseDay(day).toLocaleDateString(undefined, {month:'short', day:'numeric', year:parseDay(day).getFullYear() !== new Date().getFullYear() ? 'numeric' : undefined});
const timestamp = date => date ? new Date(date).toLocaleString(undefined, {year:'numeric',month:'short',day:'numeric',hour:'2-digit',minute:'2-digit'}) : '—';
const badge = value => `<span class="badge ${value}">${icon(value === 'memorized' ? 'check' : value === 'memorizing' ? 'book' : 'clock')}${labels[value]}</span>`;

async function api(path, method = 'GET', body) {
  const res = await fetch(`/api/${path}`, {method, headers: body !== undefined ? {'Content-Type':'application/json'} : {}, body: body === undefined ? undefined : JSON.stringify(body), signal:AbortSignal.timeout(15000)});
  const result = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(result.error || `Request failed (${res.status}). Please try again.`);
  return result;
}

async function load() {
  // A save must refresh after any in-flight read, which may predate the save.
  if (pendingLoad) { await pendingLoad; return load(); }
  pendingLoad = fetchState();
  try { await pendingLoad; } finally { pendingLoad = null; }
}

async function fetchState() {
  $('#refresh').disabled = true;
  try {
    data = await api('state');
    ready = true;
    if (selectedPerson && !personByID(selectedPerson)) selectedPerson = 0;
    $('#connection-dot').className = 'connection-dot online';
    $('#connection-text').textContent = 'Shared & up to date';
    $('#error-banner').classList.add('hidden');
    render();
  } catch (err) {
    $('#connection-dot').className = 'connection-dot offline';
    $('#connection-text').textContent = 'Connection lost';
    $('#error-banner').textContent = `Could not load the circle. ${err.name === 'TimeoutError' ? 'The server took too long to respond.' : err.message} Use the refresh button to reconnect.`;
    $('#error-banner').classList.remove('hidden');
    if (!ready) $('#content').innerHTML = empty('Your circle is a moment away', 'The server could not be reached. Refresh to try again.', 'retry', 'Try again');
  } finally {
    $('#refresh').disabled = false;
  }
}

function render() {
  renderPeople();
  const entries = selectedEntries();
  const counts = Object.fromEntries(['upcoming','memorizing','memorized'].map(s => [s, entries.filter(e => e.status === s).length]));
  const stats = [
    {title:'Circle members',value:selectedPerson ? 1 : data.people.length,note:selectedPerson ? 'One meaningful journey' : 'Growing together',symbol:'users'},
    {title:'Memorizing',value:counts.memorizing,note:'A little progress every day',symbol:'book'},
    {title:'Memorized',value:counts.memorized,note:'Surahs held close',symbol:'checkCircle'},
    {title:'Upcoming',value:counts.upcoming,note:'The next steps on our path',symbol:'calendar',gold:true},
  ];
  $('#stats').innerHTML = stats.map(s => `<div class="stat"><div class="stat-top">${s.title}<span class="stat-icon ${s.gold ? 'gold' : ''}">${icon(s.symbol)}</span></div><div class="stat-number">${s.value}${s.symbol !== 'users' ? '<small>surahs</small>' : ''}</div><div class="stat-note">${s.note}</div></div>`).join('');
  $('#count-all').textContent = entries.length;
  for (const s of Object.keys(counts)) $(`#count-${s}`).textContent = counts[s];
  const name = personByID(selectedPerson)?.name;
  const title = view === 'journey' ? name ? `${name}’s memorization` : 'Our memorization' : view === 'schedule' ? name ? `${name}’s schedule` : 'Our schedule' : name ? `${name}’s activity` : 'Our activity';
  $('#section-title').textContent = title;
  $('#section-eyebrow').textContent = view === 'journey' ? 'A SHARED COMMITMENT' : view === 'schedule' ? 'MAKE ROOM FOR WHAT MATTERS' : 'SMALL STEPS, REMEMBERED';
  $('#section-description').textContent = view === 'journey' ? name ? `${counts.memorized} of 114 surahs memorized · Every step counts.` : 'Every surah is a step forward.' : view === 'schedule' ? 'Target dates for the surahs still ahead of us.' : 'A record of the care you put into your journey.';
  $('#breadcrumb-current').textContent = view === 'journey' ? 'Our journey' : view === 'schedule' ? 'Schedule' : 'Activity';
  $('#manage-person').classList.toggle('hidden', !name);
  $('#status-tabs').classList.toggle('hidden', view !== 'journey');
  $$('.nav-item').forEach(el => { el.classList.toggle('active',el.dataset.view === view); el.setAttribute('aria-current',el.dataset.view === view ? 'page' : 'false'); });
  $$('.tab').forEach(el => { el.classList.toggle('active',el.dataset.status === status); el.setAttribute('aria-pressed',String(el.dataset.status === status)); });
  $('#add-surah').disabled = !ready;
  if (!data.people.length) {
    $('#content').innerHTML = empty('Your circle starts here', 'Add someone to your circle, then choose the first surah on their journey.', 'person', 'Add your first person');
  } else if (view === 'journey') renderJourney(entries);
  else if (view === 'schedule') renderSchedule(entries);
  else renderActivity();
}

function renderPeople() {
  $('#people-list').innerHTML = `<button class="person-filter ${!selectedPerson ? 'active' : ''}" data-person="0" aria-pressed="${!selectedPerson}"><span class="avatar all-avatar">${icon('users')}</span><span class="name">Everyone</span><span class="person-count">${data.people.length}</span></button>` + data.people.map(p => `<button class="person-filter ${selectedPerson === p.id ? 'active' : ''}" data-person="${p.id}" aria-pressed="${selectedPerson === p.id}">${avatar(p)}<span class="name" dir="auto">${escapeHTML(p.name)}</span><span class="person-count">${data.entries.filter(e => e.person_id === p.id && e.status === 'memorized').length}</span></button>`).join('') + `<button class="person-filter mobile-add" data-action="person">${icon('plus')}Add person</button>`;
}

function matches(e) {
  if (!query) return true;
  const s = surahByID(e.surah), p = personByID(e.person_id);
  return `${s?.number} ${s?.name} ${s?.arabic} ${p?.name} ${e.notes || ''} ${e.message || ''}`.toLocaleLowerCase().includes(query);
}

function empty(title, description, action, label) {
  return `<div class="empty-state"><span class="empty-symbol" aria-hidden="true">۞</span><h3>${escapeHTML(title)}</h3><p>${escapeHTML(description)}</p>${action ? `<button class="button primary" data-action="${action}">${icon(action === 'retry' ? 'refresh' : 'plus')}${escapeHTML(label)}</button>` : ''}</div>`;
}

function renderJourney(entries) {
  const ordered = {memorizing:0,upcoming:1,memorized:2};
  const filtered = entries.filter(e => (status === 'all' || status === e.status) && matches(e)).sort((a,b) => ordered[a.status]-ordered[b.status] || (a.target_date || '9999').localeCompare(b.target_date || '9999') || a.surah-b.surah);
  $('#content').innerHTML = filtered.length ? `<div class="entry-grid">${filtered.map(card).join('')}</div>` : entries.length ? empty('A little quiet here', 'No surahs match this view. Try another status or search.', '', '') : empty('The first step is a small one', 'Choose a surah, give it a little time, and watch your journey grow.', 'surah', 'Add a surah');
}

function card(e) {
  const s = surahByID(e.surah), p = personByID(e.person_id);
  let dateLabel = e.status === 'memorized' ? `Completed ${shortDate(localDay(new Date(e.completed_at)))}` : e.target_date ? `Target ${shortDate(e.target_date)}` : 'No target date';
  const overdue = e.target_date && e.status !== 'memorized' && e.target_date < localDay();
  if (overdue) dateLabel = `Overdue · ${shortDate(e.target_date)}`;
  return `<article class="entry-card"><div class="card-top">${badge(e.status)}<button class="icon-button edit-entry" data-edit="${e.id}" aria-label="Edit ${escapeHTML(s.name)} for ${escapeHTML(p.name)}">${icon('edit')}</button></div><div class="card-body"><div class="surah-heading"><div><div class="surah-number">SURAH ${String(s.number).padStart(3,'0')}</div><h3>${escapeHTML(s.name)}</h3></div><span class="surah-arabic" lang="ar" dir="rtl">${s.arabic}</span></div><div class="card-person">${avatar(p)}<span dir="auto">${escapeHTML(p.name)}</span></div>${e.notes ? `<p class="entry-notes" dir="auto">${escapeHTML(e.notes)}</p>` : ''}</div><div class="card-footer"><span class="card-date ${overdue ? 'overdue' : ''}" title="${escapeHTML(e.status === 'memorized' ? timestamp(e.completed_at) : e.target_date || 'No target date set')}">${icon(e.status === 'memorized' ? 'checkCircle' : 'calendar')}${escapeHTML(dateLabel)}</span>${e.status !== 'memorized' ? `<button class="card-action" data-advance="${e.id}">${e.status === 'upcoming' ? 'Start memorizing' : 'Mark memorized'}</button>` : `<button class="card-action" data-edit="${e.id}">View details</button>`}</div></article>`;
}

function renderSchedule(entries) {
  const filtered = entries.filter(e => e.status !== 'memorized' && matches(e)).sort((a,b) => (a.target_date || '9999').localeCompare(b.target_date || '9999') || a.surah-b.surah);
  if (!filtered.length) { $('#content').innerHTML = empty('Room for your next step', 'No pending surahs in this view. Add an upcoming surah and a target date to plan ahead.', 'surah', 'Plan a surah'); return; }
  const today = localDay(), nextWeek = new Date(); nextWeek.setDate(nextWeek.getDate()+7);
  const groups = {'Overdue':[], 'Today':[], 'Next 7 days':[], 'Later':[], 'Without a date':[]};
  for (const e of filtered) groups[!e.target_date ? 'Without a date' : e.target_date < today ? 'Overdue' : e.target_date === today ? 'Today' : e.target_date <= localDay(nextWeek) ? 'Next 7 days' : 'Later'].push(e);
  $('#content').innerHTML = Object.entries(groups).filter(([,es]) => es.length).map(([title,es]) => `<section class="schedule-group"><h3>${title}<span>${es.length}</span></h3>${es.map(e => { const s = surahByID(e.surah), p = personByID(e.person_id), day = e.target_date ? parseDay(e.target_date) : null; return `<div class="schedule-row"><div class="schedule-day">${day ? day.getDate() : '·'}<small>${day ? escapeHTML(day.toLocaleDateString(undefined,{month:'short',year:day.getFullYear() !== new Date().getFullYear() ? 'numeric' : undefined}).toLocaleUpperCase()) : 'TBD'}</small></div><div class="schedule-detail"><h4>${escapeHTML(s.name)}</h4><p dir="auto">${escapeHTML(p.name)}${e.notes ? ` · ${escapeHTML(e.notes.slice(0,90))}` : ''}</p></div>${badge(e.status)}<button class="icon-button" data-edit="${e.id}" aria-label="Edit ${escapeHTML(s.name)} for ${escapeHTML(p.name)}">${icon('edit')}</button></div>`; }).join('')}</section>`).join('');
}

function renderActivity() {
  const events = data.events.filter(e => (!selectedPerson || e.person_id === selectedPerson) && matches(e));
  $('#content').innerHTML = events.length ? `<div class="activity-list">${events.map(e => { const p = personByID(e.person_id), s = surahByID(e.surah); return `<div class="activity-row">${avatar(p)}<div class="activity-body"><p><strong dir="auto">${escapeHTML(p.name)}</strong>${s ? ` · ${escapeHTML(s.name)}` : ''}</p><small>${escapeHTML(e.message)}</small></div><time class="activity-time" datetime="${escapeHTML(e.created_at)}">${escapeHTML(timestamp(e.created_at))}</time></div>`; }).join('')}</div><p class="activity-note">Showing matching events from the latest 200 changes across the circle. Times use your device’s time zone.</p>` : empty('A journey worth remembering', 'Changes to your circle and surahs will appear here.', '', '');
}

function toast(message) {
  clearTimeout(toastTimer); $('#toast').textContent = message; $('#toast').classList.remove('hidden');
  toastTimer = setTimeout(() => $('#toast').classList.add('hidden'), 4000);
}

function openPerson(edit = null) {
  editingPerson = edit;
  $('#person-form').reset(); $('#person-form .form-error').textContent = '';
  $('#person-title').textContent = edit ? 'A name in our circle' : 'Welcome someone new';
  $('#person-name').value = edit?.name || '';
  $('#delete-person').classList.toggle('hidden', !edit);
  $('#person-dialog').showModal(); $('#person-name').focus();
}

function fillSurahs(filter = '', selected = '') {
  const q = filter.trim().toLocaleLowerCase();
  const options = data.surahs.filter(s => `${s.number} ${s.name} ${s.arabic}`.toLocaleLowerCase().includes(q));
  $('#entry-surah').innerHTML = options.length ? `<option value="" disabled ${selected ? '' : 'selected'}>Choose a surah</option>` + options.map(s => `<option value="${s.number}">${s.number}. ${escapeHTML(s.name)} — ${s.arabic}</option>`).join('') : '<option value="">No surahs found</option>';
  if (selected && options.some(s => s.number === Number(selected))) $('#entry-surah').value = selected;
}

function openEntry(edit = null) {
  if (!ready) return;
  if (!data.people.length) { addAfterPerson = true; openPerson(); return; }
  editingEntry = edit;
  $('#entry-form').reset(); $('#entry-form .form-error').textContent = '';
  $('#entry-title').textContent = edit ? 'A little care for this surah' : 'Add a surah';
  $('#entry-person').innerHTML = data.people.map(p => `<option value="${p.id}">${escapeHTML(p.name)}</option>`).join('');
  $('#entry-person').value = edit?.person_id || selectedPerson || data.people[0].id;
  $('#entry-status').value = edit?.status || 'upcoming';
  fillSurahs('',edit?.surah || '');
  $('#entry-person').disabled = !!edit; $('#entry-surah').disabled = !!edit; $('#surah-search').disabled = !!edit;
  $('#entry-target').value = edit?.target_date || ''; $('#entry-notes').value = edit?.notes || '';
  $('#delete-entry').classList.toggle('hidden', !edit);
  $('#entry-timestamps').classList.toggle('hidden', !edit);
  $('#entry-timestamps').innerHTML = edit ? [['Added',edit.created_at],['Started',edit.started_at],['Memorized',edit.completed_at],['Last updated',edit.updated_at]].filter(([,t]) => t).map(([label,t]) => `<div><strong>${label}</strong> · ${escapeHTML(timestamp(t))}</div>`).join('') + '<div>Times are shown in your device’s time zone.</div>' : '';
  $('#entry-dialog').showModal();
  (edit ? $('#entry-status') : $('#entry-person')).focus();
}

function confirmRemoval(title, description) {
  return new Promise(resolve => {
    $('#confirm-title').textContent = title; $('#confirm-description').textContent = description;
    const dialog = $('#confirm-dialog'); dialog.returnValue = '';
    dialog.addEventListener('close',() => resolve(dialog.returnValue === 'remove'),{once:true});
    dialog.showModal();
  });
}

async function submitForm(form, action) {
  const controls = $$('button',form), previous = controls.map(b => b.disabled);
  controls.forEach(b => { b.disabled = true; }); $('.form-error',form).textContent = '';
  try { await action(); } catch (err) { $('.form-error',form).textContent = err.message; }
  finally { controls.forEach((b,i) => { b.disabled = previous[i]; }); }
}

$('#person-form').addEventListener('submit',event => {
  event.preventDefault();
  submitForm(event.currentTarget, async () => {
    const p = await api(editingPerson ? `people/${editingPerson.id}` : 'people',editingPerson ? 'PATCH' : 'POST',{name:$('#person-name').value.trim()});
    if (!editingPerson) selectedPerson = p.id;
    $('#person-dialog').close(); toast(editingPerson ? 'Name updated.' : 'Welcome to the circle.');
    await load();
    if (addAfterPerson) { addAfterPerson = false; openEntry(); }
  });
});

$('#entry-form').addEventListener('submit',event => {
  event.preventDefault();
  submitForm(event.currentTarget,async () => {
    const input = {person_id:Number($('#entry-person').value),surah:Number($('#entry-surah').value),status:$('#entry-status').value,target_date:$('#entry-target').value,notes:$('#entry-notes').value,updated_at:editingEntry?.updated_at || ''};
    await api(editingEntry ? `entries/${editingEntry.id}` : 'entries', editingEntry ? 'PUT' : 'POST',input);
    $('#entry-dialog').close(); toast('Your surah is saved. One step at a time.'); await load();
  });
});

$('#delete-person').addEventListener('click',async () => {
  const p = editingPerson;
  if (!await confirmRemoval(`Remove ${p.name}?`, 'This will permanently remove this person, all their surahs, and their activity history.')) return;
  submitForm($('#person-form'),async () => { await api(`people/${p.id}`,'DELETE',{}); $('#person-dialog').close(); selectedPerson = 0; toast('Person removed.'); await load(); });
});
$('#delete-entry').addEventListener('click',async () => {
  const e = editingEntry;
  if (!await confirmRemoval('Remove this surah?', 'This will remove the surah from this person’s plan. A record of its removal will remain in Activity.')) return;
  submitForm($('#entry-form'),async () => { await api(`entries/${e.id}`,'DELETE',{updated_at:e.updated_at}); $('#entry-dialog').close(); toast('Surah removed from the plan.'); await load(); });
});

$('#surah-search').addEventListener('input',event => fillSurahs(event.target.value,$('#entry-surah').value));
$('#search').addEventListener('input',event => { query = event.target.value.trim().toLocaleLowerCase(); render(); });
$('#refresh').addEventListener('click',load);
$('#add-surah').addEventListener('click',() => openEntry());
$('#add-person').addEventListener('click',() => { addAfterPerson = false; openPerson(); });
$('#add-person-small').addEventListener('click',() => { addAfterPerson = false; openPerson(); });
$('#manage-person').addEventListener('click',() => openPerson(personByID(selectedPerson)));
$$('.close-dialog').forEach(el => el.addEventListener('click',() => { addAfterPerson = false; el.closest('dialog').close(); }));
$('#person-dialog').addEventListener('cancel',() => { addAfterPerson = false; });
$$('.nav-item').forEach(el => el.addEventListener('click',() => { view = el.dataset.view; if (ready) render(); }));
$$('.tab').forEach(el => el.addEventListener('click',() => { status = el.dataset.status; if (ready) render(); }));

document.addEventListener('click',async event => {
  const personButton = event.target.closest('[data-person]');
  if (personButton) { selectedPerson = Number(personButton.dataset.person); render(); return; }
  const action = event.target.closest('[data-action]')?.dataset.action;
  if (action === 'person') { addAfterPerson = false; openPerson(); }
  if (action === 'surah') openEntry();
  if (action === 'retry') load();
  const editButton = event.target.closest('[data-edit]');
  if (editButton) { const e = data.entries.find(e => e.id === Number(editButton.dataset.edit)); if (e) openEntry(e); }
  const advanceButton = event.target.closest('[data-advance]');
  if (advanceButton) {
    const e = data.entries.find(e => e.id === Number(advanceButton.dataset.advance));
    if (!e) return;
    advanceButton.disabled = true;
    try {
      const next = e.status === 'upcoming' ? 'memorizing' : 'memorized';
      await api(`entries/${e.id}`,'PUT',{person_id:e.person_id,surah:e.surah,status:next,target_date:e.target_date,notes:e.notes,updated_at:e.updated_at});
      toast(next === 'memorized' ? 'Alhamdulillah. Another surah held close.' : 'A new step in your journey.'); await load();
    } catch (err) { toast(err.message); await load(); }
    finally { advanceButton.disabled = false; }
  }
});

async function exportData() {
  if (!ready) return;
  try {
    const snapshot = await api('state');
    const blob = new Blob([JSON.stringify({exported_at:new Date().toISOString(),...snapshot},null,2)],{type:'application/json'});
    const href = URL.createObjectURL(blob), link = document.createElement('a');
    link.href = href; link.download = `hifz-${localDay()}.json`; link.click(); setTimeout(() => URL.revokeObjectURL(href),1000);
    toast('Your circle’s data has been exported.');
  } catch (err) { toast(err.message); }
}
$('#export-data').addEventListener('click',exportData);
$('#export-mobile').addEventListener('click',exportData);

$('#add-surah').disabled = true;
load();
setInterval(() => { if (!document.hidden && !$$('dialog[open]').length) load(); },30000);
document.addEventListener('visibilitychange',() => { if (!document.hidden && !$$('dialog[open]').length) load(); });
