// Shared helpers, loaded before the other scripts.

// Builds a DOM element. Text always goes through text nodes, never innerHTML,
// so user-provided names cannot inject markup.
function h(tag, props = {}, ...children) {
    const el = document.createElement(tag);
    Object.entries(props).forEach(([key, value]) => {
        if (key.startsWith('on')) el.addEventListener(key.slice(2), value);
        else el[key] = value;
    });
    el.append(...children.flat().filter(child => child !== null && child !== undefined));
    return el;
}

// The account this page shows. The server refuses the calls once the browser is
// logged in as someone else, or no longer.
let accountId = null;

function apiFetch(path, options = {}) {
    const headers = { ...options.headers, ...(accountId ? { 'X-Account-Id': accountId } : {}) };
    return fetch(path, { credentials: 'same-origin', ...options, headers }).then((res) => {
        if (res.status === 401 && accountId) document.dispatchEvent(new Event('sessionlost'));
        return res;
    });
}

// Calls the JSON API. Never throws: status is 0 on a network failure.
async function api(method, path, body) {
    try {
        const res = await apiFetch(path, {
            method,
            headers: body ? { 'Content-Type': 'application/json' } : {},
            body: body ? JSON.stringify(body) : undefined
        });
        const isJSON = (res.headers.get('Content-Type') || '').startsWith('application/json');
        return { ok: res.ok, status: res.status, data: isJSON ? await res.json() : null };
    } catch (error) {
        return { ok: false, status: 0, data: null };
    }
}

// Runs an action when the form is submitted, ignoring a second submit until the
// first one is done.
function onSubmit(form, action) {
    form.addEventListener('submit', async (e) => {
        e.preventDefault();
        if (form.ariaBusy === 'true') return;
        form.ariaBusy = 'true';
        try {
            await action();
        } finally {
            form.ariaBusy = 'false';
        }
    });
}

function emptyMessage(text) {
    return h('p', { className: 'rate-empty' }, text);
}

// French message for a failed API call; specific maps a status to its own text.
function apiError(res, specific = {}) {
    return specific[res.status] || {
        0: 'Erreur réseau.',
        401: 'Session expirée, reconnectez-vous.',
        403: "Vous n'avez pas le droit de faire cela.",
        429: 'Trop de tentatives, réessayez plus tard.'
    }[res.status] || 'Une erreur est survenue.';
}

// Non-blocking notification replacing window.alert().
function showToast(message, type = 'info') {
    const container = document.getElementById('toasts');
    const toast = h('div', { className: `toast toast-${type}`, role: 'status' },
        h('span', {}, message),
        h('button', { type: 'button', className: 'toast-close', ariaLabel: 'Fermer', onclick: () => dismiss() }, '\u00d7'));
    container.append(toast);
    requestAnimationFrame(() => toast.classList.add('visible'));
    const timer = setTimeout(dismiss, type === 'error' ? 8000 : 4000);
    function dismiss() {
        clearTimeout(timer);
        toast.classList.remove('visible');
        toast.addEventListener('transitionend', () => toast.remove(), { once: true });
        setTimeout(() => toast.remove(), 400);
    }
}

// SQLite dates are UTC, without a timezone marker.
function formatDate(sqlDate, timeStyle = 'short') {
    return new Date(sqlDate.replace(' ', 'T') + 'Z')
        .toLocaleString('fr-FR', { dateStyle: 'short', timeStyle });
}

function ratingEmoji(rating, who) {
    const info = emojiMappings[rating === null ? '' : rating];
    return h('span', { className: 'rating-emoji', title: `${who} : ${info.humanized}` }, info.emoji);
}

// Tinder-like dragging of a card, with a finger or the mouse. directions lists
// the accepted ones among left, right, up and down.
function attachSwipe(card, { directions, enabled, onSwipe }) {
    const THRESHOLD = 80;
    let start = null;
    let dragging = false;

    const directionOf = (dx, dy) => {
        const horizontal = Math.abs(dx) >= Math.abs(dy);
        const direction = horizontal ? (dx < 0 ? 'left' : 'right') : (dy < 0 ? 'up' : 'down');
        const far = Math.max(Math.abs(dx), Math.abs(dy)) >= THRESHOLD;
        return far && directions.includes(direction) ? direction : null;
    };
    const reset = () => {
        start = null;
        dragging = false;
        card.style.transform = '';
        card.classList.remove('dragging');
        delete card.dataset.swipe;
    };

    card.addEventListener('pointerdown', (e) => {
        if (!e.isPrimary || e.button !== 0 || !enabled()) return;
        start = { x: e.clientX, y: e.clientY };
    });
    card.addEventListener('pointermove', (e) => {
        if (!start || !e.isPrimary) return;
        const dx = e.clientX - start.x;
        const dy = e.clientY - start.y;
        if (!dragging) {
            if (Math.hypot(dx, dy) < 10) return; // still a click
            dragging = true;
            card.setPointerCapture(e.pointerId);
            card.classList.add('dragging');
        }
        const vertical = directions.includes('up') ? dy : 0;
        card.style.transform = `translate(${dx}px, ${vertical}px) rotate(${dx / 20}deg)`;
        card.dataset.swipe = directionOf(dx, dy) || '';
    });
    card.addEventListener('pointerup', (e) => {
        if (!start || !e.isPrimary) return;
        const direction = dragging ? directionOf(e.clientX - start.x, e.clientY - start.y) : null;
        reset();
        if (direction) onSwipe(direction);
    });
    card.addEventListener('pointercancel', reset);
}
