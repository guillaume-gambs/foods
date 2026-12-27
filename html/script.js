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
    }

    // Whether the name or the category contains the query, already normalized.
    matches(food, query) {
        return this.normalize(food.name).includes(query) || this.normalize(food.category).includes(query);
    }

    search() {
        const query = this.normalize(document.getElementById('searchInput').value);
        const accepts = (filters, value) => filters.length === 0 || filters.includes(value);
        this.displayFoods(this.foods.filter(food => accepts(this.categoryFilters, food.category)
            && accepts(this.ratingFilters, String(food.rating)) && this.matches(food, query)));
        if (this.mode === 'search') this.syncURL();
    }

    displayFoods(foods) {
        const rows = foods.map(food => h('tr', { className: food.rating === '' ? 'rating-empty' : `rating-${food.rating}` },
            h('td', { className: 'emoji-cell' }, emojiMappings[food.rating].emoji),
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