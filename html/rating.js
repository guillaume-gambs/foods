// "Noter" panel: quick card-by-card rating, full list and history.

const QUICK_ACTIONS = { left: 1, right: 3, up: 5, down: 'skip' };

// Common foods, rated first by everyone: people who each rate a few foods at random
// have too few in common to be compared. The first STARTER_SIZE of them that are in
// the catalog are used.
const STARTER_SIZE = 40;
const STARTER_FOODS = [
    'Poulet', 'Tomate crue', 'Fraise', 'Pâtes', 'Saumon', 'Camembert', 'Pizza', 'Carotte', 'Café', 'Œuf',
    'Champignon', 'Banane', 'Crevette', 'Riz', 'Courgette', 'Raclette', 'Steak haché', 'Avocat', 'Moutarde', 'Épinard',
    'Chocolat noir', 'Thon', 'Oignon', 'Bleu', 'Frites', 'Pomme', 'Aubergine', 'Sushi', 'Jambon blanc', 'Brocoli',
    'Moule', 'Yaourt', 'Haricot vert', 'Coriandre', "Gigot d'agneau", 'Ananas', 'Soupe de légumes', 'Olive', 'Chèvre', 'Betterave',
    'Lentille', 'Poivron', 'Noix de coco', 'Ail', 'Cabillaud', 'Concombre', 'Endive cuite', 'Huître', 'Melon', 'Thé',
    'Curry', 'Entrecôte', 'Chou-fleur', 'Citron', 'Pomme de terre', 'Saucisses', 'Feta', 'Couscous', 'Petit pois', 'Mangue'
];

Object.assign(FoodApp.prototype, {
    setupRating() {
        document.getElementById('rateSearch').addEventListener('input', () => this.renderRateList());
        document.getElementById('rateProfile').addEventListener('change', () => this.loadRateFoods());
        document.querySelectorAll('.rate-view-btn').forEach(btn => {
            btn.addEventListener('click', () => this.showRateView(btn.dataset.view, true));
        });

        const buttons = document.getElementById('quickButtons');
        for (let n = 0; n <= 5; n++) {
            const { emoji, humanized } = emojiMappings[n];
            buttons.append(h('button', { type: 'button', className: 'quick-btn', onclick: () => this.quickAnswer(n) },
                h('span', { className: 'quick-emoji' }, emoji), h('span', {}, humanized)));
        }
        document.getElementById('quickSkip').addEventListener('click', () => this.quickAnswer('skip'));
        document.getElementById('quickUndo').addEventListener('click', () => this.quickUndo());
        attachSwipe(document.getElementById('quickCard'), {
            directions: ['left', 'right', 'up', 'down'],
            enabled: () => this.quick.queue.length > 0 && !this.quick.busy,
            onSwipe: (direction) => this.quickAnswer(QUICK_ACTIONS[direction])
        });
    },

    populateRateProfiles() {
        const select = document.getElementById('rateProfile');
        const profiles = (this.user && this.user.profiles) || [];
        select.replaceChildren(...profiles.map(p => h('option', { value: p.slug }, p.name)));
        if (profiles.length === 0) {
            select.append(h('option', { value: '' }, 'Aucun profil éditable'));
        }
        return this.loadRateFoods();
    },

    async loadRateFoods() {
        const slug = document.getElementById('rateProfile').value;
        const res = slug ? await api('GET', `/api/foods?profile=${encodeURIComponent(slug)}`) : null;
        if (document.getElementById('rateProfile').value !== slug) return; // changed meanwhile
        this.rateFoods = res && res.ok ? res.data : [];
        this.rateError = res && !res.ok ? apiError(res) : '';

        const byName = new Map(this.rateFoods.map(food => [this.normalize(food.name), food]));
        this.starterFoods = STARTER_FOODS.map(name => byName.get(this.normalize(name))).filter(Boolean).slice(0, STARTER_SIZE);

        // The others are shuffled so that nobody rates 40 vegetables in a row.
        const unrated = food => food.rating === '';
        const queue = this.rateFoods.filter(food => unrated(food) && !this.starterFoods.includes(food));
        for (let i = queue.length - 1; i > 0; i--) {
            const j = Math.floor(Math.random() * (i + 1));
            [queue[i], queue[j]] = [queue[j], queue[i]];
        }
        this.quick = { queue: [...this.starterFoods.filter(unrated), ...queue], done: [], busy: false };

        const isNew = this.rateFoods.length > 0 && this.rateFoods.every(unrated);
        this.showRateView(isNew ? 'quick' : this.rateView);
    },

    showRateView(view, push = false) {
        this.rateView = view;
        if (this.mode === 'rate') this.syncURL(push);
        document.querySelectorAll('.rate-view-btn').forEach(btn => {
            btn.classList.toggle('selected', btn.dataset.view === view);
        });
        ['quick', 'list', 'history'].forEach(name => {
            document.getElementById(`rate-${name}`).hidden = name !== view;
        });
        if (view === 'quick') this.renderQuick();
        if (view === 'list') this.renderRateList();
        if (view === 'history') this.loadHistory();
    },

    // ---- Quick rating ----
    renderQuick() {
        const { queue } = this.quick;
        // Only what has not been changed from the list since can be undone.
        const done = this.quick.done.filter(({ food, answer }) => food.rating === (answer === 'skip' ? '' : answer));
        this.quick.done = done;
        while (queue.length && queue[0].rating !== '') queue.shift(); // rated from the list meanwhile
        const countRated = foods => foods.filter(food => food.rating !== '').length;
        const rated = countRated(this.rateFoods);
        const total = this.rateFoods.length;
        // A first goal within reach, before the whole catalog.
        const starting = this.starterFoods.includes(queue[0]);
        const [count, goal] = starting ? [countRated(this.starterFoods), this.starterFoods.length] : [rated, total];
        document.getElementById('quickProgress').textContent = starting
            ? `Pour commencer : ${count} / ${goal} aliments courants notés` : `${count} / ${goal} aliments notés`;
        document.getElementById('quickBar').style.width = `${goal ? count / goal * 100 : 0}%`;
        document.getElementById('quickUndo').disabled = done.length === 0;

        const food = queue[0];
        document.getElementById('quickControls').hidden = !food;
        document.getElementById('quickName').textContent = food ? food.name
            : this.rateError ? this.rateError : total && rated === total ? '🎉 Tout est noté !' : 'Plus rien à noter ici.';
        document.getElementById('quickCategory').textContent = food ? food.category
            : rated < total ? 'Les aliments passés reviendront à la prochaine visite.' : '';
    },

    // answer is a rating, or 'skip'.
    async quickAnswer(answer) {
        const quick = this.quick;
        const food = quick.queue[0];
        if (!food || quick.busy) return;
        quick.busy = true;
        const saved = answer === 'skip' || await this.setRating(food, answer);
        quick.busy = false;
        if (saved) {
            quick.queue = quick.queue.filter(other => other !== food);
            quick.done.push({ food, answer });
        }
        if (quick === this.quick) this.renderQuick();
    },

    async quickUndo() {
        const quick = this.quick;
        const last = quick.done.at(-1);
        if (!last || quick.busy) return;
        const { food, answer } = last;
        quick.busy = true;
        const undone = answer === 'skip' || await this.setRating(food, null);
        quick.busy = false;
        if (undone) {
            quick.done.pop();
            quick.queue.unshift(food);
        }
        if (quick === this.quick) this.renderQuick();
    },

    // Returns true when the key was used.
    quickKey(e) {
        // e.code, not e.key: digits need Shift on a French keyboard.
        const digit = /^(?:Digit|Numpad)([0-5])$/.exec(e.code);
        const arrow = /^Arrow(Left|Right|Up|Down)$/.exec(e.code);
        if (digit) this.quickAnswer(Number(digit[1]));
        else if (arrow) this.quickAnswer(QUICK_ACTIONS[arrow[1].toLowerCase()]);
        else if (e.code === 'Backspace') this.quickUndo();
        else return false;
        return true;
    },

    // ---- Full list ----
    renderRateList() {
        const rows = this.findFoods(this.rateFoods, document.getElementById('rateSearch').value).foods
            .map(food => this.buildRateRow(food));
        document.getElementById('rateList').replaceChildren(
            ...(rows.length ? rows : [emptyMessage(this.rateError || 'Aucun aliment.')]));
    },

    buildRateRow(food) {
        const id = `rate-food-${food.id}`;
        const button = (label, title, rating, extra = '') => {
            const selected = food.rating === (rating === null ? '' : rating);
            return h('button', {
                type: 'button',
                className: `smiley-btn${extra}${selected ? ' selected' : ''}`,
                title,
                ariaLabel: `${food.name} : ${title}`,
                ariaPressed: String(selected),
                onclick: async (e) => {
                    const buttons = [...e.currentTarget.parentElement.children];
                    const position = buttons.indexOf(e.currentTarget);
                    buttons.forEach(b => { b.disabled = true; }); // one change at a time
                    await this.setRating(food, rating);
                    const row = document.getElementById(id); // the list may have been redrawn
                    if (!row) return;
                    const updated = this.buildRateRow(food);
                    row.replaceWith(updated);
                    updated.querySelectorAll('button')[position].focus({ preventScroll: true });
                }
            }, label);
        };
        return h('div', { className: 'rate-row', id },
            h('div', { className: 'rate-row-info' },
                h('span', { className: 'rate-row-name' }, food.name),
                h('span', { className: 'rate-row-category' }, food.category)),
            h('div', { className: 'rate-smileys' },
                [0, 1, 2, 3, 4, 5].map(n => button(emojiMappings[n].emoji, emojiMappings[n].humanized, n)),
                button('✖', 'Effacer la note', null, ' clear-btn')));
    },

    // Saves a rating (null clears it) and returns whether it worked.
    async setRating(food, rating) {
        const slug = document.getElementById('rateProfile').value;
        if (!slug) return false;
        const res = await api('PUT', `/api/foods/${food.id}/rating`, { profile: slug, rating });
        if (!res.ok) {
            // It may have been saved all the same: read the list again next time.
            if (res.status === 0) this.rateError = apiError(res);
            showToast(apiError(res, { 0: "Erreur réseau : la note n'est peut-être pas enregistrée.", 404: "Vous ne pouvez pas noter ce profil, ou l'aliment n'existe plus." }), 'error');
            return false;
        }
        food.rating = rating === null ? '' : rating;

        // The search has its own copy of Guillaume's ratings.
        if (slug === 'guillaume') {
            const shared = this.foods.find(f => f.id === food.id);
            if (shared) shared.rating = food.rating;
            this.refreshExplore();
        }
        return true;
    },

    // ---- History ----
    async loadHistory() {
        const slug = document.getElementById('rateProfile').value;
        const container = document.getElementById('rate-history');
        if (!slug) {
            container.replaceChildren();
            return;
        }
        const res = await api('GET', `/api/profiles/${encodeURIComponent(slug)}/history`);
        if (document.getElementById('rateProfile').value !== slug) return;
        if (!res.ok) {
            container.replaceChildren(emptyMessage(apiError(res)));
            return;
        }
        const label = (rating) => {
            const info = emojiMappings[rating === null ? '' : rating];
            return `${info.emoji} ${info.humanized}`;
        };
        container.replaceChildren(...(res.data.length === 0
            ? [emptyMessage('Aucun changement de note pour le moment.')]
            : res.data.map(c => h('div', { className: 'rate-row' },
                h('div', { className: 'rate-row-info' },
                    h('span', { className: 'rate-row-name' }, c.food),
                    h('span', { className: 'rate-row-category' },
                        `${formatDate(c.changed_at)}${c.changed_by ? ` par ${c.changed_by}` : ''}`)),
                h('div', {}, `${label(c.old)} → ${label(c.new)}`)))));
    }
});
