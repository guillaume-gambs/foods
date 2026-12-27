// "Deviner" panel: guess whether somebody likes a food.

Object.assign(FoodApp.prototype, {
    setupGame() {
        document.getElementById('gamePlayer').addEventListener('change', (e) => {
            e.target.blur(); // the arrow keys must answer, not change the person
            this.loadGame(true);
        });
        document.getElementById('nextBtn').addEventListener('click', () => this.nextQuestion());
        document.querySelectorAll('.choice-btn').forEach(btn => {
            btn.addEventListener('click', () => this.makeGuess(btn.dataset.choice));
        });
        attachSwipe(document.getElementById('gameCard'), {
            directions: ['left', 'right'],
            enabled: () => this.gameFoods.length > 0,
            onSwipe: (direction) => this.gameMove(direction)
        });
    },

    // Offers the lists the visitor may see, except their own.
    async openGame(wanted) {
        const select = document.getElementById('gamePlayer');
        const previous = wanted || select.value;
        await this.loadProfiles();
        const others = this.profiles.filter(p => p.relation !== 'self');
        select.replaceChildren(...this.profileOptions(others));
        const slugs = others.map(p => p.slug);
        const chosen = [previous, 'guillaume', slugs[0]].find(slug => slugs.includes(slug));
        if (chosen) select.value = chosen;
        if (chosen !== this.gameSlug || !chosen || this.gameFoods.length === 0) await this.loadGame();
        else {
            this.syncURL();
            await this.loadRecords();
        }
    },

    // Starts a new game on the selected person's list.
    async loadGame(push = false) {
        const slug = document.getElementById('gamePlayer').value;
        if (this.mode === 'game') this.syncURL(push);
        // No play on the previous list while this one loads.
        this.gameFoods = [];
        this.gameState.currentFood = null;
        document.getElementById('nextBtn').hidden = true;
        document.getElementById('choiceButtons').style.display = 'none';
        document.getElementById('result').style.display = 'none';
        document.getElementById('currentCategory').textContent = '';
        document.getElementById('gamePlayerBox').hidden = !slug;
        const res = slug ? await api('GET', `/api/foods?profile=${encodeURIComponent(slug)}`) : null;
        if (document.getElementById('gamePlayer').value !== slug) return; // changed meanwhile
        const giveUp = (reason) => {
            this.gameSlug = null; // tried again next time
            document.getElementById('gameRecords').hidden = true;
            document.getElementById('currentFood').textContent = reason;
        };
        if (this.profilesError) return giveUp(this.profilesError);
        if (res && !res.ok) return giveUp(apiError(res, { 404: "Cette liste n'est plus visible." }));

        const person = this.profiles.find(p => p.slug === slug);
        this.gameSlug = slug;
        this.gameName = person ? person.name : '';
        const records = await this.loadRecords();
        if (this.gameSlug !== slug) return;
        if (!records && slug && this.hasServerRecord()) return giveUp('Vos records ne sont pas disponibles. Réessayez plus tard.');
        this.gameFoods = res ? res.data.filter(food => food.rating !== '') : [];
        this.gameState.bestStreak = records ? records.mine : this.loadBestStreak();
        Object.assign(this.gameState, { score: 0, streak: 0, total: 0, currentFood: null, answered: false, usedFoods: [] });
        this.updateGameStats();

        const ready = this.gameFoods.length > 0;
        document.getElementById('nextBtn').hidden = !ready;
        document.getElementById('currentFood').textContent = ready ? `Que pense ${this.gameName} de...`
            : slug ? `${this.gameName} n'a encore rien noté.`
            : this.user ? 'Ajoutez un ami ou rejoignez une famille pour jouer.'
            : 'Connectez-vous pour deviner les goûts de votre famille et de vos amis.';
        document.getElementById('nextBtn').textContent = 'Commencer';
    },

    // Players with a profile have their record on the server, others in their browser.
    hasServerRecord() {
        return Boolean(this.user?.profiles.length);
    },

    // Best streaks of the player, their family and friends. Returns null
    // for visitors, whose record only lives in their browser.
    async loadRecords() {
        const slug = this.gameSlug;
        const box = document.getElementById('gameRecords');
        const canPlay = Boolean(slug) && this.hasServerRecord();
        const res = canPlay ? await api('GET', `/api/records?profile=${encodeURIComponent(slug)}`) : null;
        if (this.gameSlug !== slug) return null;
        box.hidden = !(res && res.ok);
        if (box.hidden) {
            box.replaceChildren();
            return null;
        }
        const medal = (i) => ['🥇', '🥈', '🥉'][i] || `${i + 1}.`;
        box.replaceChildren(
            h('h3', {}, '🏆 Records de vos proches'),
            ...res.data.records.map((r, i) => h('div', { className: `rate-row${r.me ? ' me' : ''}` },
                h('div', { className: 'rate-row-info' },
                    h('span', { className: 'rate-row-name' }, `${medal(i)} ${r.name}${r.me ? ' (vous)' : ''}`),
                    h('span', { className: 'rate-row-category' }, `en devinant ${r.guessed || "quelqu'un d'autre"}`)),
                h('span', {}, `${r.streak} d'affilée`))),
            ...res.data.waiting.map(name => h('div', { className: 'rate-row' },
                h('span', {}, name), h('span', { className: 'rate-row-category' }, "n'a pas encore joué"))),
            ...(res.data.records.length + res.data.waiting.length ? []
                : [emptyMessage('Ajoutez un ami ou rejoignez une famille pour comparer vos records.')]));
        return res.data;
    },

    async saveRecord(streak, previous) {
        if (!this.hasServerRecord()) {
            this.saveBestStreak();
            return;
        }
        if (this.user.impersonated_by) return;
        const slug = this.gameSlug;
        const res = await api('POST', '/api/records', { profile: slug, streak });
        if (res.ok) {
            await this.loadRecords();
        } else if (this.gameSlug === slug && this.gameState.bestStreak === streak) {
            this.gameState.bestStreak = previous; // so that the next good streak is sent
            this.updateGameStats();
            document.getElementById('result').append(h('div', { className: 'result-line' }, `⚠️ Record non enregistré. ${apiError(res)}`));
        }
    },

    // Left = dislikes, right = likes. Between questions, both go to the next one.
    gameMove(direction) {
        if (!this.gameState.currentFood || this.gameState.answered) this.nextQuestion();
        else this.makeGuess(direction === 'left' ? 'dislike' : 'like');
    },

    nextQuestion() {
        if (this.gameFoods.length === 0) return;
        const state = this.gameState;
        if (state.usedFoods.length >= this.gameFoods.length) state.usedFoods = [];
        const available = this.gameFoods.filter(food => !state.usedFoods.includes(food.name));
        const food = available[Math.floor(Math.random() * available.length)];
        state.currentFood = food;
        state.usedFoods.push(food.name);
        state.answered = false;

        document.getElementById('currentFood').textContent = food.name;
        document.getElementById('currentCategory').textContent = food.category;
        document.getElementById('choiceButtons').style.display = 'flex';
        document.getElementById('result').style.display = 'none';
        document.getElementById('nextBtn').textContent = 'Nouvelle question';
    },

    makeGuess(guess) {
        const state = this.gameState;
        if (state.answered || !state.currentFood) return;
        state.answered = true;
        state.total++;

        // 0 and 1 are dislikes; 2 ("Bof") to 5 count as likes.
        const { name, rating } = state.currentFood;
        const correct = guess === (rating <= 1 ? 'dislike' : 'like');
        const line = (text) => h('div', { className: 'result-line' }, text);
        const answer = line(`${name} : ${emojiMappings[rating].emoji} ${emojiMappings[rating].humanized}`);
        const result = document.getElementById('result');

        if (correct) {
            state.score++;
            state.streak++;
            const isRecord = state.streak > state.bestStreak;
            if (isRecord) {
                const previous = state.bestStreak;
                state.bestStreak = state.streak;
                this.saveRecord(state.streak, previous);
            }
            const plural = state.streak > 1 ? 's' : '';
            result.replaceChildren(h('div', {}, '🎉 Correct !'), answer,
                line(`Série de ${state.streak} bonne${plural} réponse${plural} !`),
                ...(isRecord && state.streak > 1 ? [line('🏆 Nouveau record !')] : []));
        } else {
            state.streak = 0;
            result.replaceChildren(
                h('div', {}, `❌ Incorrect ! Vous pensiez que ${this.gameName} ${guess === 'like' ? 'aime' : "n'aime pas"} cet aliment`),
                answer);
        }
        result.className = `result ${correct ? 'correct' : 'incorrect'}`;
        result.style.display = 'block';
        document.getElementById('choiceButtons').style.display = 'none';
        this.updateGameStats();
    }
});
