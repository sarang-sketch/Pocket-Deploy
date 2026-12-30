(() => {
  'use strict';

  const POLL_INTERVAL_MS = 3000;
  const AUTHOR_STORAGE_KEY = 'fieldboard:author';
  const DELETE_ARM_MS = 3500;
  const CATEGORY_LABELS = {
    idea: 'Idea',
    bug: 'Bug',
    question: 'Question',
    win: 'Win',
  };

  const state = {
    board: 'FieldBoard',
    items: [],
    filter: 'all',
    pollTimer: null,
    fetching: false,
    armedDeleteId: null,
    armedTimer: null,
  };

  const boardTitleEl = document.getElementById('board-title');
  const pillEl = document.getElementById('connection-pill');
  const pillTextEl = document.getElementById('connection-text');
  const formEl = document.getElementById('item-form');
  const titleInput = document.getElementById('item-title');
  const noteInput = document.getElementById('item-note');
  const categorySelect = document.getElementById('item-category');
  const authorInput = document.getElementById('item-author');
  const submitBtn = document.getElementById('submit-btn');
  const feedbackEl = document.getElementById('form-feedback');
  const filterBar = document.getElementById('filter-bar');
  const syncMetaEl = document.getElementById('sync-meta');
  const gridEl = document.getElementById('items-grid');
  const emptyEl = document.getElementById('empty-state');
  const emptyTitleEl = document.getElementById('empty-title');
  const emptyHintEl = document.getElementById('empty-hint');

  const countEls = {
    all: document.getElementById('count-all'),
    idea: document.getElementById('count-idea'),
    bug: document.getElementById('count-bug'),
    question: document.getElementById('count-question'),
    win: document.getElementById('count-win'),
  };

  function loadAuthor() {
    try {
      const saved = window.localStorage.getItem(AUTHOR_STORAGE_KEY);
      if (saved) authorInput.value = saved;
    } catch {
      // Ignore storage access errors in restricted browsing modes.
    }
  }

  function saveAuthor(name) {
    try {
      if (name) window.localStorage.setItem(AUTHOR_STORAGE_KEY, name);
    } catch {
      // Ignore storage access errors.
    }
  }

  function setConnection(kind, label) {
    pillEl.setAttribute('data-state', kind);
    pillTextEl.textContent = label;
  }

  function showFormError(msg) {
    if (!msg) {
      feedbackEl.hidden = true;
      feedbackEl.textContent = '';
      return;
    }
    feedbackEl.textContent = msg;
    feedbackEl.hidden = false;
  }

  function formatTime(iso) {
    const date = new Date(iso);
    if (Number.isNaN(date.getTime())) return '';
    const diffSec = Math.max(0, Math.round((Date.now() - date.getTime()) / 1000));
    if (diffSec < 10) return 'just now';
    if (diffSec < 60) return diffSec + 's ago';
    const diffMin = Math.round(diffSec / 60);
    if (diffMin < 60) return diffMin + 'm ago';
    const diffHr = Math.round(diffMin / 60);
    if (diffHr < 24) return diffHr + 'h ago';
    return date.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
  }

  function makeSvgIcon(pathData, viewBox) {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('viewBox', viewBox);
    svg.setAttribute('width', '15');
    svg.setAttribute('height', '15');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    const path = document.createElementNS(ns, 'path');
    path.setAttribute('d', pathData);
    svg.appendChild(path);
    return svg;
  }

  function clearArmedDelete() {
    state.armedDeleteId = null;
    if (state.armedTimer) {
      window.clearTimeout(state.armedTimer);
      state.armedTimer = null;
    }
  }

  function updateCounts() {
    const counts = { all: state.items.length, idea: 0, bug: 0, question: 0, win: 0 };
    for (const item of state.items) {
      if (Object.prototype.hasOwnProperty.call(counts, item.category)) {
        counts[item.category]++;
      }
    }
    for (const [key, el] of Object.entries(countEls)) {
      if (el) el.textContent = String(counts[key] || 0);
    }
  }

  function buildCard(item) {
    const article = document.createElement('article');
    article.className = 'card item-card';
    article.setAttribute('data-item-id', String(item.id));

    const head = document.createElement('div');
    head.className = 'item-head';

    const badge = document.createElement('span');
    badge.className = 'badge';
    const safeCat = Object.prototype.hasOwnProperty.call(CATEGORY_LABELS, item.category) ? item.category : 'idea';
    badge.setAttribute('data-category', safeCat);
    badge.textContent = CATEGORY_LABELS[safeCat];

    const timeEl = document.createElement('span');
    timeEl.className = 'item-time';
    timeEl.textContent = formatTime(item.createdAt);

    head.append(badge, timeEl);

    const titleEl = document.createElement('h3');
    titleEl.className = 'item-title';
    titleEl.textContent = item.title;

    article.append(head, titleEl);

    if (item.note) {
      const noteEl = document.createElement('p');
      noteEl.className = 'item-note';
      noteEl.textContent = item.note;
      article.appendChild(noteEl);
    }

    const foot = document.createElement('div');
    foot.className = 'item-foot';

    const authorEl = document.createElement('span');
    authorEl.className = 'item-author';
    authorEl.textContent = 'by ' + item.author;

    const actions = document.createElement('div');
    actions.className = 'item-actions';

    const voteBtn = document.createElement('button');
    voteBtn.type = 'button';
    voteBtn.className = 'btn-vote';
    voteBtn.setAttribute('aria-label', 'Upvote ' + item.title + ' (currently ' + item.votes + ')');
    voteBtn.append(makeSvgIcon('M10 15V5M5 10l5-5 5 5', '0 0 20 20'));
    const voteCount = document.createElement('span');
    voteCount.textContent = String(item.votes);
    voteBtn.appendChild(voteCount);
    voteBtn.addEventListener('click', () => handleVote(item.id, voteBtn));

    const isArmed = state.armedDeleteId === item.id;
    const delBtn = document.createElement('button');
    delBtn.type = 'button';
    delBtn.className = 'btn-delete';
    delBtn.setAttribute('data-armed', String(isArmed));
    delBtn.setAttribute('aria-label', isArmed ? 'Confirm delete ' + item.title : 'Delete ' + item.title);
    delBtn.textContent = isArmed ? 'Confirm' : 'Delete';
    delBtn.addEventListener('click', () => handleDelete(item.id, delBtn));

    actions.append(voteBtn, delBtn);
    foot.append(authorEl, actions);
    article.appendChild(foot);
    return article;
  }

  function render() {
    boardTitleEl.textContent = state.board;
    document.title = state.board;
    updateCounts();

    const visible = state.filter === 'all'
      ? state.items
      : state.items.filter(item => item.category === state.filter);

    const nodes = visible.map(buildCard);
    gridEl.replaceChildren(...nodes);

    if (visible.length === 0) {
      emptyEl.hidden = false;
      if (state.items.length === 0) {
        emptyTitleEl.textContent = 'No cards yet';
        emptyHintEl.textContent = 'Try adding an idea above';
      } else {
        emptyTitleEl.textContent = 'No matching cards';
        emptyHintEl.textContent = 'Try switching filters or adding one above';
      }
    } else {
      emptyEl.hidden = true;
    }
  }

  async function readErrorMessage(resp) {
    try {
      const data = await resp.json();
      if (data && typeof data.error === 'string') return data.error;
    } catch {
      // Fallback below.
    }
    return 'Request failed (HTTP ' + resp.status + ').';
  }

  async function fetchItems() {
    if (state.fetching) return;
    state.fetching = true;
    try {
      const resp = await fetch('/api/items', { cache: 'no-store' });
      if (!resp.ok) throw new Error(await readErrorMessage(resp));
      const data = await resp.json();
      if (typeof data.board === 'string' && data.board.trim()) {
        state.board = data.board.trim();
      }
      state.items = Array.isArray(data.items) ? data.items : [];
      setConnection('live', 'Live');
      syncMetaEl.textContent = 'Synced ' + new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
      render();
    } catch {
      setConnection('offline', 'Offline');
      syncMetaEl.textContent = 'Retrying connection…';
    } finally {
      state.fetching = false;
    }
  }

  function schedulePoll() {
    if (state.pollTimer) window.clearTimeout(state.pollTimer);
    state.pollTimer = window.setTimeout(async () => {
      if (!document.hidden) {
        await fetchItems();
      }
      schedulePoll();
    }, POLL_INTERVAL_MS);
  }

  async function handleSubmit(event) {
    event.preventDefault();
    showFormError('');

    const title = titleInput.value.trim();
    const note = noteInput.value.trim();
    const category = categorySelect.value;
    const author = authorInput.value.trim() || 'Phone';

    if (!title) {
      showFormError('Please enter a short title before posting.');
      titleInput.focus();
      return;
    }

    submitBtn.disabled = true;
    try {
      const resp = await fetch('/api/items', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title, note, category, author }),
      });
      if (!resp.ok) {
        showFormError(await readErrorMessage(resp));
        return;
      }
      saveAuthor(authorInput.value.trim());
      titleInput.value = '';
      noteInput.value = '';
      clearArmedDelete();
      await fetchItems();
      titleInput.focus();
    } catch {
      showFormError('Could not reach the board server. Check your Wi-Fi connection.');
    } finally {
      submitBtn.disabled = false;
    }
  }

  async function handleVote(itemId, button) {
    button.disabled = true;
    try {
      const resp = await fetch('/api/items/' + encodeURIComponent(String(itemId)) + '/vote', {
        method: 'POST',
      });
      if (!resp.ok) throw new Error(await readErrorMessage(resp));
      await fetchItems();
    } catch {
      setConnection('offline', 'Offline');
    } finally {
      button.disabled = false;
    }
  }

  async function handleDelete(itemId, button) {
    if (state.armedDeleteId !== itemId) {
      clearArmedDelete();
      state.armedDeleteId = itemId;
      state.armedTimer = window.setTimeout(() => {
        clearArmedDelete();
        render();
      }, DELETE_ARM_MS);
      render();
      return;
    }

    clearArmedDelete();
    button.disabled = true;
    try {
      const resp = await fetch('/api/items/' + encodeURIComponent(String(itemId)), {
        method: 'DELETE',
      });
      if (!resp.ok && resp.status !== 404) throw new Error(await readErrorMessage(resp));
      await fetchItems();
    } catch {
      setConnection('offline', 'Offline');
    } finally {
      button.disabled = false;
    }
  }

  filterBar.addEventListener('click', event => {
    const chip = event.target.closest('.filter-chip');
    if (!chip) return;
    const nextFilter = chip.getAttribute('data-filter') || 'all';
    state.filter = nextFilter;
    for (const btn of filterBar.querySelectorAll('.filter-chip')) {
      btn.setAttribute('aria-pressed', String(btn === chip));
    }
    clearArmedDelete();
    render();
  });

  formEl.addEventListener('submit', handleSubmit);
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) fetchItems();
  });

  loadAuthor();
  render();
  fetchItems().finally(schedulePoll);
})();
