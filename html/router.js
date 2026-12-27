// Keeps the URL in step with what is on screen, so that a page can be reloaded,
// bookmarked or shared, and the Back button works. Examples:
//   #/explorer?q=pomme&categorie=Fruit   #/comparer/guillaume/lea   #/noter/lea/liste
// Hash routes need nothing from the server.

const ROUTES = {
    explorer: 'search', deviner: 'game', comparer: 'compare', familles: 'family',
    noter: 'rate', suggerer: 'suggest', admin: 'admin', parametres: 'account', compte: 'account', guide: 'guide'
};
const RATE_VIEWS = { rapide: 'quick', liste: 'list', historique: 'history' };
const ADMIN_VIEWS = {
    demandes: 'requests', suggestions: 'suggestions', aliments: 'foods', comptes: 'users', historique: 'history', journal: 'logs'
};
const PRIVATE_MODES = ['family', 'rate', 'admin', 'account'];
const ADMIN_MODES = ['admin', 'account', 'guide']; // all an admin account can open

// Not map[key]: "constructor" is a key of every object.
const valueOf = (map, key) => (Object.hasOwn(map, key) ? map[key] : undefined);
const keyOf = (map, value) => Object.keys(map).find(key => map[key] === value);

Object.assign(FoodApp.prototype, {
    setupRouter() {
        // Fired by Back and Forward, and by editing the hash by hand.
        window.addEventListener('popstate', () => this.applyRoute());
    },

    currentRoute() {
        const value = (id) => document.getElementById(id).value;
        const segments = [keyOf(ROUTES, this.mode)];
        let query = '';
        if (this.mode === 'search') {
            const params = new URLSearchParams();
            if (value('searchInput')) params.set('q', value('searchInput'));
            this.categoryFilters.forEach(c => params.append('categorie', c));
            this.ratingFilters.forEach(r => params.append('note', r));
            query = params.size ? `?${params}` : '';
        }
        if (this.mode === 'game') segments.push(value('gamePlayer'));
        if (this.mode === 'compare') segments.push(value('compareA'), value('compareB'));
        if (this.mode === 'family' && this.shownFamily) segments.push(this.shownFamily);
        if (this.mode === 'rate' && value('rateProfile')) {
            segments.push(value('rateProfile'), keyOf(RATE_VIEWS, this.rateView));
        }
        if (this.mode === 'admin') segments.push(keyOf(ADMIN_VIEWS, this.adminView));
        return `#/${segments.filter(Boolean).map(encodeURIComponent).join('/')}${query}`;
    },

    // push adds a step for the Back button; otherwise the current one is updated.
    syncURL(push = false) {
        if (!this.routerReady) return; // the initial URL has not been read yet
        const route = this.currentRoute();
        if (route === location.hash) return;
        history[push ? 'pushState' : 'replaceState'](null, '', route);
    },

    // Opens a panel following a user action.
    async openMode(mode) {
        this.pendingRoute = null;
        this.switchMode(mode);
        this.shownFamily = null;
        this.syncURL(true);
        if (mode === 'guide') window.scrollTo(0, 0); // its link is at the bottom of the page
        await this.loadMode(mode);
    },

    async loadMode(mode, segments = []) {
        if (mode === 'game') await this.openGame(segments[0]);
        if (mode === 'compare') await this.openCompare(segments[0], segments[1]);
        if (mode === 'family') await this.openFamilies(Number(segments[0]) || null);
        if (mode === 'admin') {
            await Promise.all([this.loadAdmin(), this.showAdminView(valueOf(ADMIN_VIEWS, segments[0]) || this.adminView)]);
        }
        if (mode === 'account') this.openAccount();
        if (mode === 'guide') await this.loadAdminGuide();
        if (mode === 'rate') {
            const select = document.getElementById('rateProfile');
            const [slug, view] = segments;
            const other = [...select.options].some(o => o.value === slug) && select.value !== slug;
            if (other) select.value = slug;
            if (other || this.rateError) {
                await this.loadRateFoods();
            }
            this.showRateView(valueOf(RATE_VIEWS, view) || this.rateView);
        }
    },

    // Shows what the URL describes.
    async applyRoute() {
        const [path, query] = location.hash.replace(/^#\/?/, '').split('?');
        const segments = path.split('/').map(segment => {
            try { return decodeURIComponent(segment); } catch (error) { return ''; }
        });
        if (segments[0] === 'journal') segments.unshift('admin'); // its former address
        let mode = valueOf(ROUTES, segments.shift()) || 'search';

        if (PRIVATE_MODES.includes(mode) && !this.user) {
            this.switchMode('search');
            this.openModal('loginModal');
            this.pendingRoute = location.hash; // resumed after the login
            this.routerReady = true;
            return;
        }
        if (mode === 'account' && this.user.impersonated_by) mode = 'search';
        if (mode === 'admin' && this.user.role !== 'admin') mode = 'search';
        if (['rate', 'family'].includes(mode) && this.user.profiles.length === 0) mode = 'search';
        if (this.user?.role === 'admin' && !ADMIN_MODES.includes(mode)) mode = 'admin';

        this.closeModals();
        this.pendingRoute = null;
        this.routerReady = true;
        this.shownFamily = null;
        this.switchMode(mode);
        if (mode === 'search') {
            const params = new URLSearchParams(query);
            document.getElementById('searchInput').value = params.get('q') || '';
            this.categoryFilters = params.getAll('categorie');
            this.ratingFilters = params.getAll('note');
            this.refreshExplore();
        }
        await this.loadMode(mode, segments);
        this.syncURL();
    }
});
