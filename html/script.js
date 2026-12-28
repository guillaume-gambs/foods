// Core of the application: state, search and keyboard. Loaded after ui.js; the
// other scripts add their methods to FoodApp.

// Emoji and French label of each rating
const emojiMappings = {
    '': { emoji: '❓', humanized: 'Pas noté' },
    '0': { emoji: '😖', humanized: 'Je déteste' },
    '1': { emoji: '😞', humanized: "Je n'aime pas" },
    '2': { emoji: '😐', humanized: 'Bof' },
    '3': { emoji: '😋', humanized: "J'aime" },
    '4': { emoji: '😍', humanized: "J'adore" },
    '5': { emoji: '🤩', humanized: 'Mon favori' }
};

// Drops the mark of a plural. Short words are kept: "riz", "noix", "pois".
function singular(word) {
    return word.length < 5 ? word : word.replace(/s$/, '').replace(/([aeo]u)x$/, '$1');
}

// Whether one letter added, removed or replaced, or two swapped, turn a into b. The
// first letter must be right: "œuf" is not a typo of "bœuf".
function oneTypoAway(a, b) {
    let start = 0;
    while (start < a.length && a[start] === b[start]) start++;
    let [endA, endB] = [a.length, b.length];
    while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
        endA--;
        endB--;
    }
    const [restA, restB] = [a.slice(start, endA), b.slice(start, endB)];
    const typo = (restA.length <= 1 && restB.length <= 1)
        || (restA.length === 2 && restA === [...restB].reverse().join(''));
    return start > 0 && typo;
}

class FoodApp {
    constructor() {
        this.foods = [];
        this.foodsError = '';
        this.categoryFilters = [];
        this.ratingFilters = [];

        // Navigation state (see router.js)
        this.mode = 'search';
        this.routerReady = false;
        this.pendingRoute = null;
        this.shownFamily = null;

        // Auth + notation state
        this.user = null;
        this.rateFoods = [];
        this.starterFoods = [];
        this.rateError = '';
        this.rateView = 'list';
        this.quick = { queue: [], done: [], busy: false };

        // Comparison + families state
        this.profiles = [];
        this.profilesError = '';
        this.families = [];
        this.friends = [];

        // Log page state
        this.adminView = 'requests';
        this.logPaged = false;
        this.logFilter = '';
        this.logOldest = null;

        // Game state
        this.gameFoods = [];
        this.gameSlug = null;
        this.gameName = '';
        this.gameState = {
            score: 0,
            streak: 0,
            bestStreak: this.loadBestStreak(),
            total: 0,
            currentFood: null,
            answered: false,
            usedFoods: []
        };

        this.init();
    }

    async init() {
        await this.loadFoods();
        this.setupEventListeners();
        this.initializeFilters();
        this.initializeSuggestForm();
        this.search();
        this.updateGameStats();
        // Without an answer, the page asks to reload rather than show a visitor's view.
        if (await this.checkAuth()) await this.applyRoute();
    }

    async loadFoods() {
        const res = await api('GET', '/api/foods');
        this.foods = res.ok ? res.data : [];
        this.foodsError = res.ok ? '' : apiError(res);
    }

    setupEventListeners() {
        // Mode switcher
        document.querySelectorAll('[data-mode]').forEach(btn => {
            btn.addEventListener('click', () => this.openMode(btn.dataset.mode));
        });

        document.getElementById('searchInput').addEventListener('input', () => this.search());
        document.getElementById('filterToggle').addEventListener('click', (e) => {
            const open = document.getElementById('filters').classList.toggle('open');
            e.currentTarget.ariaExpanded = String(open);
        });

        this.setupGame();
        this.setupAccount();
        this.setupRating();
        this.setupSocial();
        this.setupLogs();
        this.setupRouter();

        document.addEventListener('keydown', (e) => this.handleKey(e));
    }

    // Keyboard shortcuts of the visible panel, unless the user is typing.
    handleKey(e) {
        if (e.repeat || e.ctrlKey || e.altKey || e.metaKey) return;
        if (e.target.closest('input, textarea, select')) return;
        if (document.querySelector('dialog[open]')) return;

        const panel = document.querySelector('.content-panel.active').id;
        let used = false;
        if (panel === 'game-panel' && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
            this.gameMove(e.key === 'ArrowLeft' ? 'left' : 'right');
            used = true;
        } else if (panel === 'rate-panel' && this.rateView === 'quick') {
            used = this.quickKey(e);
        }
        if (used) e.preventDefault();
    }

    switchMode(mode) {
        this.mode = mode;
        document.querySelectorAll('[data-mode]').forEach(btn => {
            btn.classList.toggle('active', btn.dataset.mode === mode);
        });

        document.querySelectorAll('.content-panel').forEach(panel => {
            panel.classList.toggle('active', panel.id === `${mode}-panel`);
        });
    }

    // Makes typed text and names comparable: case, accents, ligatures, curly
    // apostrophes and extra spaces do not count.
    normalize(str) {
        return str.toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '')
            .replace(/œ/g, 'oe').replace(/æ/g, 'ae').replace(/’/g, "'").replace(/\s+/g, ' ').trim();
    }

    // Redraws the search after this.foods changed, keeping the selected filters.
    refreshExplore() {
        const has = (key, value) => this.foods.some(food => String(food[key]) === value);
        this.categoryFilters = this.categoryFilters.filter(c => has('category', c));
        this.ratingFilters = this.ratingFilters.filter(r => has('rating', r));
        this.initializeFilters();
        this.updateFilterDisplay();
        this.search();
    }

    initializeFilters() {
        const tag = (label, value, onclick) => {
            const button = h('button', { type: 'button', className: 'tag', ariaPressed: 'false', onclick }, label);
            button.dataset.value = value;
            return button;
        };
        const ratings = [...new Set(this.foods.map(food => food.rating))]
            .sort((a, b) => (a === '' ? -1 : a) - (b === '' ? -1 : b));
        document.getElementById('categoryFilters').replaceChildren(...this.categories().map(category =>
            tag(category, category, () => this.toggleFilter(this.categoryFilters, category))));
        document.getElementById('ratingFilters').replaceChildren(...ratings.map(rating =>
            tag(emojiMappings[rating].humanized, rating, () => this.toggleFilter(this.ratingFilters, String(rating)))));
    }

    categories() {
        return [...new Set(this.foods.map(food => food.category))].sort((a, b) => a.localeCompare(b, 'fr'));
    }

    initializeSuggestForm() {
        const option = (value, label = value) => h('option', { value }, label);
        const select = document.getElementById('suggestCategory');
        document.getElementById('foodCategories').replaceChildren(...this.categories().map(value => option(value)));
        select.replaceChildren(option('', 'Choisir une catégorie'),
            ...this.categories().map(value => option(value)), option('new', '➕ Nouvelle catégorie'));
        select.onchange = () => {
            if (select.value !== 'new') return;
            select.value = '';
            this.openModal('promptModal');
            document.getElementById('promptTitle').textContent = 'Nom de la nouvelle catégorie';
            document.getElementById('promptInput').value = '';
            this.promptCallback = (name) => {
                if (name) select.lastElementChild.before(option(name));
                select.value = name;
            };
        };
    }

    // Adds the value to the selected ones, or removes it.
    toggleFilter(selected, value) {
        const index = selected.indexOf(value);
        if (index === -1) selected.push(value);
        else selected.splice(index, 1);
        this.updateFilterDisplay();
        this.search();
    }

    updateFilterDisplay() {
        const show = (id, selected) => document.querySelectorAll(`#${id} .tag`).forEach(tag => {
            const active = selected.includes(tag.dataset.value);
            tag.classList.toggle('selected', active);
            tag.ariaPressed = String(active);
        });
        show('categoryFilters', this.categoryFilters);
        show('ratingFilters', this.ratingFilters);
        const count = this.categoryFilters.length + this.ratingFilters.length;
        document.getElementById('filterToggle').textContent = count ? `🎚️ Filtrer (${count})` : '🎚️ Filtrer';
    }

    words(text) {
        return this.normalize(text).split(/[^\p{L}\p{N}]+/u).filter(Boolean);
    }

    // Foods whose name or category has a word starting with each word of the query,
    // singular or plural. Without any, those whose name is one typo away.
    findFoods(foods, query) {
        const wanted = this.words(query).map(singular);
        const matching = (accepts) => foods.filter((food) => {
            const name = this.words(food.name);
            const category = this.words(food.category);
            return wanted.every(word => accepts(word, name, category));
        });
        const exact = matching((word, name, category) => [...name, ...category].some(w => w.startsWith(word)));
        if (exact.length) return { foods: exact, close: false };
        const close = matching((word, name) => name.some(w => w.startsWith(word)
            || (word.length >= 4 && oneTypoAway(word, singular(w)))));
        return { foods: close, close: close.length > 0 };
    }

    search() {
        const query = document.getElementById('searchInput').value.trim();
        const accepts = (filters, value) => filters.length === 0 || filters.includes(value);
        const found = this.findFoods(this.foods, query);
        const shown = found.foods.filter(food => accepts(this.categoryFilters, food.category)
            && accepts(this.ratingFilters, String(food.rating)));
        this.displayFoods(shown);
        this.showSearchHelp(query, found, shown.length);
        if (this.mode === 'search') this.syncURL();
    }

    // Tells why the results are not what was typed, and offers to ask for the
    // missing food.
    showSearchHelp(query, found, shown) {
        const help = document.getElementById('searchHelp');
        const missing = query !== '' && (found.close || found.foods.length === 0);
        const useful = this.foodsError === '' && (missing || shown === 0);
        document.getElementById('foodTable').hidden = useful && shown === 0;
        const text = !missing ? 'Aucun aliment avec ces filtres.'
            : `« ${query} » n'est pas dans la liste.${shown ? ' Résultats proches :' : ''}`;
        help.replaceChildren(...(useful ? [h('span', {}, text)] : []), ...(useful && missing ? [
            h('button', { type: 'button', className: 'small-btn', onclick: () => this.suggestFood(query) },
                '💡 Suggérer cet aliment')
        ] : []));
    }

    async suggestFood(name) {
        document.getElementById('suggestName').value = name.slice(0, 80);
        await this.openMode('suggest');
    }

    displayFoods(foods) {
        const rows = foods.map(food => h('tr', { className: food.rating === '' ? 'rating-empty' : `rating-${food.rating}` },
            h('td', { className: 'emoji-cell' },
                h('span', { className: 'emoji' }, emojiMappings[food.rating].emoji), ' ', emojiMappings[food.rating].humanized),
            h('td', {}, food.category),
            h('td', {}, food.name)));
        document.getElementById('foodTableBody').replaceChildren(...(rows.length ? rows
            : [h('tr', {}, h('td', { colSpan: 3 }, this.foodsError || 'Aucun aliment trouvé.'))]));
    }

    updateGameStats() {
        document.getElementById('score').textContent = this.gameState.score;
        document.getElementById('streak').textContent = this.gameState.streak;
        document.getElementById('bestStreak').textContent = this.gameState.bestStreak;
        document.getElementById('total').textContent = this.gameState.total;
    }

    loadBestStreak() {
        try {
            const saved = localStorage.getItem('best-streak');
            return saved ? parseInt(saved, 10) : 0;
        } catch (error) {
            console.error('best streak not read:', error);
            return 0;
        }
    }

    saveBestStreak() {
        try {
            localStorage.setItem('best-streak', this.gameState.bestStreak.toString());
        } catch (error) {
            console.error('best streak not saved:', error);
        }
    }
}

document.addEventListener('DOMContentLoaded', () => {
    new FoodApp();
});