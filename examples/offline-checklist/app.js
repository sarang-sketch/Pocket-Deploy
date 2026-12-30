(() => {
  'use strict';

  const STORAGE_KEY = 'trip_checklist_v1';

  const formEl = document.getElementById('add-form');
  const inputEl = document.getElementById('item-input');
  const categoryEl = document.getElementById('item-category');
  const errorEl = document.getElementById('form-error');
  const listEl = document.getElementById('checklist');
  const emptyEl = document.getElementById('empty-state');
  const emptyTitleEl = document.getElementById('empty-title');
  const emptyHintEl = document.getElementById('empty-hint');
  const progressBadgeEl = document.getElementById('progress-badge');
  const progressTextEl = document.getElementById('progress-text');
  const filterGroupEl = document.getElementById('filter-group');
  const clearPackedBtn = document.getElementById('clear-packed');
  const liveStatusEl = document.getElementById('live-status');
  const quickButtons = document.querySelectorAll('[data-quick]');

  let items = loadItems();
  let activeFilter = 'all';

  function loadItems() {
    try {
      const raw = window.localStorage.getItem(STORAGE_KEY);
      if (!raw) return [];
      const parsed = JSON.parse(raw);
      if (!Array.isArray(parsed)) return [];
      const clean = [];
      for (const entry of parsed) {
        if (!entry || typeof entry !== 'object') continue;
        const text = typeof entry.text === 'string' ? entry.text.trim() : '';
        if (!text) continue;
        clean.push({
          id: typeof entry.id === 'string' && entry.id ? entry.id : makeId(),
          text: text.slice(0, 120),
          category: typeof entry.category === 'string' && entry.category ? entry.category : 'Essentials',
          done: Boolean(entry.done),
        });
      }
      return clean;
    } catch {
      return [];
    }
  }

  function saveItems(nextItems) {
    items = nextItems;
    try {
      window.localStorage.setItem(STORAGE_KEY, JSON.stringify(items));
    } catch {
      // Ignore storage errors in restricted browsing modes.
    }
  }

  function makeId() {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
      return crypto.randomUUID();
    }
    return 'item_' + Date.now().toString(36) + '_' + Math.random().toString(36).slice(2, 8);
  }

  function announce(msg) {
    if (liveStatusEl) liveStatusEl.textContent = msg;
  }

  function showError(msg) {
    if (!msg) {
      errorEl.hidden = true;
      errorEl.textContent = '';
      return;
    }
    errorEl.textContent = msg;
    errorEl.hidden = false;
  }

  function addItem(text, category) {
    const trimmed = String(text || '').trim().slice(0, 120);
    if (!trimmed) {
      showError('Enter an item name before adding.');
      inputEl.focus();
      return false;
    }
    showError('');
    const next = items.concat([{
      id: makeId(),
      text: trimmed,
      category: category || categoryEl.value || 'Essentials',
      done: false,
    }]);
    saveItems(next);
    render();
    announce('Added ' + trimmed + ' to checklist.');
    return true;
  }

  function toggleItem(id, done) {
    const target = items.find(item => item.id === id);
    if (!target) return;
    const next = items.map(item => (item.id === id ? Object.assign({}, item, { done }) : item));
    saveItems(next);
    render(id);
    announce(target.text + (done ? ' marked packed.' : ' marked to pack.'));
  }

  function deleteItem(id) {
    const idx = items.findIndex(item => item.id === id);
    if (idx < 0) return;
    const removed = items[idx];
    const next = items.filter(item => item.id !== id);
    saveItems(next);
    render();
    announce('Removed ' + removed.text + '.');

    const remainingRows = listEl.querySelectorAll('.delete-btn');
    if (remainingRows.length > 0) {
      const targetBtn = remainingRows[Math.min(idx, remainingRows.length - 1)];
      if (targetBtn) targetBtn.focus();
    } else {
      inputEl.focus();
    }
  }

  function clearPacked() {
    const packedCount = items.filter(item => item.done).length;
    if (!packedCount) return;
    const next = items.filter(item => !item.done);
    saveItems(next);
    render();
    announce('Cleared ' + packedCount + ' packed item' + (packedCount === 1 ? '' : 's') + '.');
  }

  function visibleItems() {
    if (activeFilter === 'open') return items.filter(item => !item.done);
    if (activeFilter === 'done') return items.filter(item => item.done);
    return items;
  }

  function render(focusItemId) {
    const total = items.length;
    const packed = items.filter(item => item.done).length;
    progressTextEl.textContent = packed + ' of ' + total + ' packed';
    progressBadgeEl.dataset.complete = String(total > 0 && packed === total);
    clearPackedBtn.disabled = packed === 0;

    const shown = visibleItems();
    listEl.replaceChildren();

    if (shown.length === 0) {
      listEl.hidden = true;
      emptyEl.hidden = false;
      if (total === 0) {
        emptyTitleEl.textContent = 'Your checklist is empty';
        emptyHintEl.textContent = 'Add an item above or tap a quick suggestion to start packing.';
      } else if (activeFilter === 'open') {
        emptyTitleEl.textContent = 'Everything is packed';
        emptyHintEl.textContent = 'Switch to All or Packed to review completed items.';
      } else {
        emptyTitleEl.textContent = 'Nothing packed yet';
        emptyHintEl.textContent = 'Check off items as you pack them into your bag.';
      }
      return;
    }

    listEl.hidden = false;
    emptyEl.hidden = true;

    for (const item of shown) {
      const li = document.createElement('li');
      li.className = 'item-row';
      li.dataset.id = item.id;
      li.dataset.done = String(item.done);

      const label = document.createElement('label');
      label.className = 'item-label';

      const checkbox = document.createElement('input');
      checkbox.type = 'checkbox';
      checkbox.className = 'item-check';
      checkbox.checked = item.done;
      checkbox.setAttribute('aria-label', 'Mark ' + item.text + ' packed');
      checkbox.addEventListener('change', () => toggleItem(item.id, checkbox.checked));

      const content = document.createElement('span');
      content.className = 'item-content';

      const textSpan = document.createElement('span');
      textSpan.className = 'item-text';
      textSpan.textContent = item.text;

      const catSpan = document.createElement('span');
      catSpan.className = 'item-cat';
      catSpan.textContent = item.category;

      content.append(textSpan, catSpan);
      label.append(checkbox, content);

      const delBtn = document.createElement('button');
      delBtn.type = 'button';
      delBtn.className = 'delete-btn';
      delBtn.textContent = 'Remove';
      delBtn.setAttribute('aria-label', 'Remove ' + item.text);
      delBtn.addEventListener('click', () => deleteItem(item.id));

      li.append(label, delBtn);
      listEl.append(li);

      if (focusItemId && item.id === focusItemId) {
        checkbox.focus();
      }
    }
  }

  formEl.addEventListener('submit', event => {
    event.preventDefault();
    if (addItem(inputEl.value, categoryEl.value)) {
      inputEl.value = '';
      inputEl.focus();
    }
  });

  inputEl.addEventListener('input', () => {
    if (!errorEl.hidden && inputEl.value.trim()) {
      showError('');
    }
  });

  for (const btn of quickButtons) {
    btn.addEventListener('click', () => {
      addItem(btn.dataset.quick, btn.dataset.cat || 'Essentials');
    });
  }

  filterGroupEl.addEventListener('click', event => {
    const btn = event.target.closest('.filter-btn');
    if (!btn) return;
    activeFilter = btn.dataset.filter || 'all';
    for (const candidate of filterGroupEl.querySelectorAll('.filter-btn')) {
      candidate.setAttribute('aria-pressed', String(candidate === btn));
    }
    render();
  });

  clearPackedBtn.addEventListener('click', clearPacked);

  function syncFromStorage() {
    items = loadItems();
    render();
  }

  window.addEventListener('storage', event => {
    if (event.key === null || event.key === STORAGE_KEY) {
      syncFromStorage();
    }
  });
  window.addEventListener('pd-portable-data-applied', syncFromStorage);

  render();
})();
