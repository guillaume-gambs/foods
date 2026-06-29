// Mapping des émojis et descriptions
const emojiMappings = {
    '': { emoji: '❓', humanized: 'Pas noté' },
    '0': { emoji: '😖', humanized: 'Je déteste' },
    '1': { emoji: '😞', humanized: "Je n'aime pas" },
    '2': { emoji: '😐', humanized: 'Bof' },
    '3': { emoji: '😋', humanized: "J'aime" },
    '4': { emoji: '😍', humanized: "J'adore" },
    '5': { emoji: '🤩', humanized: 'Mon favori' }
};

// Application principale
class FoodApp {
    constructor() {
        this.foods = [];
        this.categoryFilters = [];
        this.ratingFilters = [];

        // Auth + notation state
        this.user = null;
        this.rateFoods = [];

        // État du jeu
        this.gameState = {
            score: 0,
            streak: 0,
            bestStreak: this.loadBestStreak(),
            total: 0,
            currentFood: null,
            answered: false,
            usedFoods: []
        };

        // Suggestions stockées localement
        this.suggestions = this.loadSuggestions();

        this.init();
    }

    async init() {
        await this.loadFoods();
        this.setupEventListeners();
        this.initializeFilters();
        this.initializeSuggestForm();
        this.displaySuggestions();
        this.search();
        this.updateGameStats();
        await this.checkAuth();
    }

    async loadFoods() {
        try {
            // Backend read API; falls back to the legacy static file if absent.
            const response = await fetch('/api/foods?profile=guillaume');
            if (!response.ok) throw new Error(`API ${response.status}`);
            this.foods = await response.json();
        } catch (error) {
            console.error("Erreur API, repli sur foods.json:", error);
            // Repli sur le fichier statique encore servi, puis sur un jeu minimal.
            try {
                const response = await fetch('foods.json');
                this.foods = await response.json();
            } catch (fallbackError) {
                console.error('Erreur lors du chargement des données:', fallbackError);
                this.foods = [
                    {"name": "Pomme", "category": "Fruit", "rating": 4},
                    {"name": "Brocoli", "category": "Légume", "rating": 4}
                ];
            }
        }
    }

    setupEventListeners() {
        // Mode switcher
        document.querySelectorAll('.mode-btn').forEach(btn => {
            btn.addEventListener('click', (e) => this.switchMode(e.target.dataset.mode));
        });

        // Recherche
        document.getElementById('searchInput').addEventListener('input', () => this.search());

        // Boutons de jeu
        document.getElementById('nextBtn').addEventListener('click', () => this.nextQuestion());
        document.querySelectorAll('.choice-btn').forEach(btn => {
            btn.addEventListener('click', (e) => this.makeGuess(e.target.dataset.choice));
        });

        // Formulaire de suggestion
        document.getElementById('suggestBtn').addEventListener('click', () => this.submitSuggestion());

        // Connexion
        document.getElementById('loginSubmit').addEventListener('click', () => this.submitLogin());
        document.getElementById('loginCancel').addEventListener('click', () => this.closeLoginModal());
        document.getElementById('loginPassword').addEventListener('keydown', (e) => {
            if (e.key === 'Enter') this.submitLogin();
        });

        // Panneau de notation
        document.getElementById('rateSearch').addEventListener('input', () => this.renderRateList());
        document.getElementById('rateProfile').addEventListener('change', () => this.loadRateFoods());
    }

    switchMode(mode) {
        // Mettre à jour les boutons
        document.querySelectorAll('.mode-btn').forEach(btn => {
            btn.classList.toggle('active', btn.dataset.mode === mode);
        });

        // Afficher le bon panel
        document.querySelectorAll('.content-panel').forEach(panel => {
            panel.classList.toggle('active', panel.id === `${mode}-panel`);
        });
    }

    removeAccents(str) {
        return str.normalize("NFD").replace(/[\u0300-\u036f]/g, "");
    }

    initializeFilters() {
        // Générer les filtres de catégories
        const categories = [...new Set(this.foods.map(food => food.category))].sort();
        const categoryContainer = document.getElementById('categoryFilters');
        categoryContainer.innerHTML = '';

        categories.forEach(category => {
            const tag = document.createElement('div');
            tag.className = 'tag';
            tag.textContent = category;
            tag.addEventListener('click', () => this.toggleCategoryFilter(category));
            categoryContainer.appendChild(tag);
        });

        // Générer les filtres de ratings
        const ratings = [...new Set(this.foods.map(food => food.rating))].sort((a, b) => {
            if (a === '') return -1;
            if (b === '') return 1;
            return a - b;
        });
        const ratingContainer = document.getElementById('ratingFilters');
        ratingContainer.innerHTML = '';

        ratings.forEach(rating => {
            const tag = document.createElement('div');
            tag.className = 'tag';
            tag.textContent = emojiMappings[rating].humanized;
            tag.dataset.rating = rating;
            tag.addEventListener('click', () => this.toggleRatingFilter(rating));
            ratingContainer.appendChild(tag);
        });
    }

    initializeSuggestForm() {
        const categories = [...new Set(this.foods.map(food => food.category))].sort();
        const select = document.getElementById('suggestCategory');
        select.innerHTML = '<option value="">Choisir une catégorie</option>';

        categories.forEach(category => {
            const option = document.createElement('option');
            option.value = category;
            option.textContent = category;
            select.appendChild(option);
        });

        // Option pour nouvelle catégorie
        const newCategoryOption = document.createElement('option');
        newCategoryOption.value = 'new';
        newCategoryOption.textContent = '➕ Nouvelle catégorie';
        select.appendChild(newCategoryOption);

        select.addEventListener('change', (e) => {
            if (e.target.value === 'new') {
                const newCategory = prompt('Nom de la nouvelle catégorie :');
                if (newCategory && newCategory.trim()) {
                    const option = document.createElement('option');
                    option.value = newCategory.trim();
                    option.textContent = newCategory.trim();
                    select.insertBefore(option, select.lastElementChild);
                    select.value = newCategory.trim();
                }
            }
        });
    }

    toggleCategoryFilter(category) {
        const index = this.categoryFilters.indexOf(category);
        if (index > -1) {
            this.categoryFilters.splice(index, 1);
        } else {
            this.categoryFilters.push(category);
        }
        this.updateFilterDisplay();
        this.search();
    }

    toggleRatingFilter(rating) {
        // Convertir le rating en string pour la comparaison cohérente
        const ratingStr = String(rating);
        const index = this.ratingFilters.indexOf(ratingStr);
        if (index > -1) {
            this.ratingFilters.splice(index, 1);
        } else {
            this.ratingFilters.push(ratingStr);
        }
        this.updateFilterDisplay();
        this.search();
    }

    updateFilterDisplay() {
        // Mettre à jour l'apparence des filtres de catégories
        document.querySelectorAll('#categoryFilters .tag').forEach(tag => {
            tag.classList.toggle('selected', this.categoryFilters.includes(tag.textContent));
        });

        // Mettre à jour l'apparence des filtres de ratings
        document.querySelectorAll('#ratingFilters .tag').forEach(tag => {
            const rating = tag.dataset.rating;
            tag.classList.toggle('selected', this.ratingFilters.includes(rating));
        });
    }

    search() {
        const input = this.removeAccents(document.getElementById('searchInput').value.toLowerCase());

        const filteredFoods = this.foods.filter(food => {
            const matchesCategoryFilter = this.categoryFilters.length === 0 ||
                this.categoryFilters.includes(food.category);
            const matchesRatingFilter = this.ratingFilters.length === 0 ||
                this.ratingFilters.includes(String(food.rating));
            const matchesSearch = input === '' ||
                this.removeAccents(food.name.toLowerCase()).includes(input) ||
                this.removeAccents(food.category.toLowerCase()).includes(input);

            return matchesCategoryFilter && matchesRatingFilter && matchesSearch;
        });

        this.displayFoods(filteredFoods);
    }

    displayFoods(foods) {
        const tbody = document.getElementById('foodTableBody');
        tbody.innerHTML = '';

        foods.forEach(food => {
            const tr = document.createElement('tr');
            const ratingClass = food.rating === '' ? 'rating-empty' : `rating-${food.rating}`;
            tr.className = ratingClass;

            tr.innerHTML = `
                <td class="emoji-cell">${emojiMappings[food.rating].emoji}</td>
                <td>${food.category}</td>
                <td>${food.name}</td>
            `;

            tbody.appendChild(tr);
        });
    }

    // Fonctions du jeu
    nextQuestion() {
        // Filtrer seulement les aliments avec une note (pas vides)
        const ratedFoods = this.foods.filter(food => food.rating !== '');

        // Réinitialiser si tous les aliments ont été utilisés
        if (this.gameState.usedFoods.length >= ratedFoods.length) {
            this.gameState.usedFoods = [];
        }

        // Sélectionner un aliment aléatoire non utilisé
        const availableFoods = ratedFoods.filter(food =>
            !this.gameState.usedFoods.includes(food.name)
        );

        if (availableFoods.length === 0) {
            this.gameState.usedFoods = [];
            this.nextQuestion();
            return;
        }

        const randomFood = availableFoods[Math.floor(Math.random() * availableFoods.length)];
        this.gameState.currentFood = randomFood;
        this.gameState.usedFoods.push(randomFood.name);
        this.gameState.answered = false;

        // Mettre à jour l'affichage
        document.getElementById('currentFood').textContent = randomFood.name;
        document.getElementById('currentCategory').textContent = randomFood.category;
        document.getElementById('choiceButtons').style.display = 'flex';
        document.getElementById('result').style.display = 'none';
        document.getElementById('nextBtn').textContent = 'Nouvelle question';

        // Réinitialiser les boutons
        document.querySelectorAll('.choice-btn').forEach(btn => {
            btn.style.opacity = '1';
            btn.disabled = false;
        });
    }

    makeGuess(guess) {
        if (this.gameState.answered || !this.gameState.currentFood) return;

        this.gameState.answered = true;
        this.gameState.total++;

        const actualRating = this.gameState.currentFood.rating;

        // Définir les catégories
        const dislikeRatings = [0, 1]; // Je déteste, Je n'aime pas
        const likeRatings = [2, 3, 4, 5]; // Bof, J'aime, J'adore, Mon favori

        // Vérifier si la prédiction est correcte
        const actualCategory = dislikeRatings.includes(actualRating) ? 'dislike' : 'like';
        const correct = guess === actualCategory;

        const resultDiv = document.getElementById('result');

        if (correct) {
            this.gameState.score++;
            this.gameState.streak++;

            // Vérifier si c'est un nouveau record
            if (this.gameState.streak > this.gameState.bestStreak) {
                this.gameState.bestStreak = this.gameState.streak;
                this.saveBestStreak();
            }

            resultDiv.className = 'result correct';
            resultDiv.innerHTML = `
                <div>🎉 Correct ! Guillaume ${emojiMappings[actualRating].humanized.toLowerCase()} ${this.gameState.currentFood.name}</div>
                <div style="margin-top: 10px; font-size: 1rem;">Note exacte : ${emojiMappings[actualRating].emoji} ${emojiMappings[actualRating].humanized}</div>
                <div style="margin-top: 10px; font-size: 1rem;">Série de ${this.gameState.streak} bonnes réponses !</div>
                ${this.gameState.streak === this.gameState.bestStreak && this.gameState.streak > 1 ? '<div style="margin-top: 10px; font-size: 1rem; color: #FFD700;">🏆 Nouveau record !</div>' : ''}
            `;
        } else {
            this.gameState.streak = 0;
            resultDiv.className = 'result incorrect';
            const expectedText = guess === 'like' ? "aime" : "n'aime pas";
            resultDiv.innerHTML = `
                <div>❌ Incorrect ! Vous pensiez qu'il ${expectedText} cet aliment</div>
                <div style="margin-top: 10px; font-size: 1rem;">En réalité, Guillaume ${emojiMappings[actualRating].humanized.toLowerCase()} ${this.gameState.currentFood.name}</div>
                <div style="margin-top: 10px; font-size: 1rem;">Note exacte : ${emojiMappings[actualRating].emoji} ${emojiMappings[actualRating].humanized}</div>
            `;
        }

        resultDiv.style.display = 'block';
        document.getElementById('choiceButtons').style.display = 'none';

        this.updateGameStats();
    }

    updateGameStats() {
        document.getElementById('score').textContent = this.gameState.score;
        document.getElementById('streak').textContent = this.gameState.streak;
        document.getElementById('bestStreak').textContent = this.gameState.bestStreak;
        document.getElementById('total').textContent = this.gameState.total;
    }

    // ---- Authentification ----
    async checkAuth() {
        try {
            const res = await fetch('/api/me', { credentials: 'same-origin' });
            this.user = res.ok ? await res.json() : null;
        } catch (error) {
            this.user = null;
        }
        this.renderUserArea();
        this.updateAuthUI();
    }

    renderUserArea() {
        const area = document.getElementById('userArea');
        area.innerHTML = '';
        if (this.user) {
            const span = document.createElement('span');
            span.className = 'user-info';
            span.textContent = `${this.user.username} (${this.user.role})`;
            const btn = document.createElement('button');
            btn.className = 'btn-link';
            btn.textContent = 'Déconnexion';
            btn.addEventListener('click', () => this.logout());
            area.appendChild(span);
            area.appendChild(btn);
        } else {
            const btn = document.createElement('button');
            btn.className = 'btn-link';
            btn.textContent = '🔐 Connexion';
            btn.addEventListener('click', () => this.openLoginModal());
            area.appendChild(btn);
        }
    }

    updateAuthUI() {
        const rateBtn = document.getElementById('rateModeBtn');
        if (this.user) {
            rateBtn.style.display = '';
            this.populateRateProfiles();
        } else {
            rateBtn.style.display = 'none';
            if (document.getElementById('rate-panel').classList.contains('active')) {
                this.switchMode('search');
            }
        }
    }

    openLoginModal() {
        document.getElementById('loginError').textContent = '';
        document.getElementById('loginUsername').value = '';
        document.getElementById('loginPassword').value = '';
        document.getElementById('loginModal').style.display = 'flex';
        document.getElementById('loginUsername').focus();
    }

    closeLoginModal() {
        document.getElementById('loginModal').style.display = 'none';
    }

    async submitLogin() {
        const username = document.getElementById('loginUsername').value.trim();
        const password = document.getElementById('loginPassword').value;
        const errorDiv = document.getElementById('loginError');
        errorDiv.textContent = '';
        if (!username || !password) {
            errorDiv.textContent = 'Identifiant et mot de passe requis.';
            return;
        }
        try {
            const res = await fetch('/api/login', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                credentials: 'same-origin',
                body: JSON.stringify({ username, password })
            });
            if (!res.ok) {
                errorDiv.textContent = res.status === 401 ? 'Identifiants invalides.' : 'Erreur de connexion.';
                return;
            }
            this.closeLoginModal();
            await this.checkAuth();
            this.switchMode('rate');
        } catch (error) {
            errorDiv.textContent = 'Erreur réseau.';
        }
    }

    async logout() {
        try {
            await fetch('/api/logout', { method: 'POST', credentials: 'same-origin' });
        } catch (error) {
            // Ignore: clear local state regardless.
        }
        this.user = null;
        this.renderUserArea();
        this.updateAuthUI();
        this.switchMode('search');
    }

    // ---- Notation ----
    populateRateProfiles() {
        const select = document.getElementById('rateProfile');
        const profiles = (this.user && this.user.profiles) || [];
        select.innerHTML = '';
        if (profiles.length === 0) {
            const opt = document.createElement('option');
            opt.value = '';
            opt.textContent = 'Aucun profil éditable';
            select.appendChild(opt);
            this.rateFoods = [];
            this.renderRateList();
            return;
        }
        profiles.forEach(p => {
            const opt = document.createElement('option');
            opt.value = p.slug;
            opt.textContent = p.name;
            select.appendChild(opt);
        });
        this.loadRateFoods();
    }

    async loadRateFoods() {
        const slug = document.getElementById('rateProfile').value;
        if (!slug) {
            this.rateFoods = [];
            this.renderRateList();
            return;
        }
        try {
            const res = await fetch(`/api/foods?profile=${encodeURIComponent(slug)}`, { credentials: 'same-origin' });
            this.rateFoods = res.ok ? await res.json() : [];
        } catch (error) {
            this.rateFoods = [];
        }
        this.renderRateList();
    }

    renderRateList() {
        const container = document.getElementById('rateList');
        const query = this.removeAccents(document.getElementById('rateSearch').value.toLowerCase());
        container.innerHTML = '';

        const filtered = this.rateFoods.filter(food =>
            query === '' ||
            this.removeAccents(food.name.toLowerCase()).includes(query) ||
            this.removeAccents(food.category.toLowerCase()).includes(query)
        );

        if (filtered.length === 0) {
            const p = document.createElement('p');
            p.className = 'rate-empty';
            p.textContent = 'Aucun aliment.';
            container.appendChild(p);
            return;
        }

        filtered.forEach(food => container.appendChild(this.buildRateRow(food)));
    }

    buildRateRow(food) {
        const row = document.createElement('div');
        row.className = 'rate-row';

        const info = document.createElement('div');
        info.className = 'rate-row-info';
        const name = document.createElement('span');
        name.className = 'rate-row-name';
        name.textContent = food.name; // textContent => pas d'injection HTML
        const cat = document.createElement('span');
        cat.className = 'rate-row-category';
        cat.textContent = food.category;
        info.appendChild(name);
        info.appendChild(cat);

        const smileys = document.createElement('div');
        smileys.className = 'rate-smileys';
        const current = food.rating === '' ? null : Number(food.rating);
        for (let n = 0; n <= 5; n++) {
            const btn = document.createElement('button');
            btn.className = 'smiley-btn' + (current === n ? ' selected' : '');
            btn.textContent = emojiMappings[String(n)].emoji;
            btn.title = emojiMappings[String(n)].humanized;
            btn.addEventListener('click', () => this.setRating(food, n));
            smileys.appendChild(btn);
        }
        const clear = document.createElement('button');
        clear.className = 'smiley-btn clear-btn' + (current === null ? ' selected' : '');
        clear.textContent = '✖';
        clear.title = 'Effacer la note';
        clear.addEventListener('click', () => this.setRating(food, null));
        smileys.appendChild(clear);

        row.appendChild(info);
        row.appendChild(smileys);
        return row;
    }

    async setRating(food, rating) {
        const slug = document.getElementById('rateProfile').value;
        if (!slug) return;
        try {
            const res = await fetch(`/api/foods/${food.id}/rating`, {
                method: 'PUT',
                headers: { 'Content-Type': 'application/json' },
                credentials: 'same-origin',
                body: JSON.stringify({ profile: slug, rating })
            });
            if (!res.ok) {
                alert(res.status === 403 ? "Vous ne pouvez pas noter ce profil." :
                    res.status === 401 ? "Session expirée, reconnectez-vous." :
                    "Erreur lors de l'enregistrement.");
                return;
            }
            food.rating = rating === null ? '' : rating;
            this.renderRateList();
        } catch (error) {
            alert('Erreur réseau.');
        }
    }

    // Fonctions de suggestion
    submitSuggestion() {
        const name = document.getElementById('suggestName').value.trim();
        const category = document.getElementById('suggestCategory').value;
        const description = document.getElementById('suggestDescription').value.trim();

        if (!name || !category) {
            alert('Veuillez remplir au moins le nom et la catégorie de l\'aliment.');
            return;
        }

        // Vérifier si l'aliment existe déjà
        const exists = this.foods.some(food =>
            food.name.toLowerCase() === name.toLowerCase()
        );

        if (exists) {
            alert('Cet aliment existe déjà dans la liste !');
            return;
        }

        // Vérifier si la suggestion existe déjà
        const suggestionExists = this.suggestions.some(suggestion =>
            suggestion.name.toLowerCase() === name.toLowerCase()
        );

        if (suggestionExists) {
            alert('Cette suggestion a déjà été faite !');
            return;
        }

        // Créer la suggestion
        const suggestion = {
            id: Date.now(),
            name: name,
            category: category,
            description: description || '',
            date: new Date().toLocaleDateString('fr-FR')
        };

        this.suggestions.unshift(suggestion);
        this.saveSuggestions();
        this.displaySuggestions();

        // Réinitialiser le formulaire
        document.getElementById('suggestName').value = '';
        document.getElementById('suggestCategory').value = '';
        document.getElementById('suggestDescription').value = '';

        // Confirmation
        alert('Merci pour votre suggestion ! Elle a été ajoutée à la liste.');
    }

    displaySuggestions() {
        const container = document.getElementById('suggestionsList');

        if (this.suggestions.length === 0) {
            container.innerHTML = '<p style="color: #666; text-align: center;">Aucune suggestion pour le moment.</p>';
            return;
        }

        container.innerHTML = this.suggestions.slice(0, 5).map(suggestion => `
            <div class="suggestion-item">
                <h4>${suggestion.name}</h4>
                <div class="category">Catégorie : ${suggestion.category}</div>
                ${suggestion.description ? `<div class="description">${suggestion.description}</div>` : ''}
                <div class="date">Suggéré le ${suggestion.date}</div>
            </div>
        `).join('');
    }

    loadSuggestions() {
        try {
            const saved = localStorage.getItem('food-suggestions');
            return saved ? JSON.parse(saved) : [];
        } catch (error) {
            console.error('Erreur lors du chargement des suggestions:', error);
            return [];
        }
    }

    saveSuggestions() {
        try {
            localStorage.setItem('food-suggestions', JSON.stringify(this.suggestions));
        } catch (error) {
            console.error('Erreur lors de la sauvegarde des suggestions:', error);
        }
    }

    loadBestStreak() {
        try {
            const saved = localStorage.getItem('best-streak');
            return saved ? parseInt(saved, 10) : 0;
        } catch (error) {
            console.error('Erreur lors du chargement du meilleur score:', error);
            return 0;
        }
    }

    saveBestStreak() {
        try {
            localStorage.setItem('best-streak', this.gameState.bestStreak.toString());
        } catch (error) {
            console.error('Erreur lors de la sauvegarde du meilleur score:', error);
        }
    }
}

// Initialiser l'application quand le DOM est prêt
document.addEventListener('DOMContentLoaded', () => {
    new FoodApp();
});