package server

import "net/http"

type guideItem struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// adminGuide is served by the API rather than written in index.html, which
// anybody can read.
var adminGuide = []guideItem{
	{"🛡️ Admin", "Le nombre à côté de l'onglet indique les demandes à traiter : comptes, chefs de famille et suggestions."},
	{"Suspendre", "Bloque la connexion et garde les données."},
	{"Supprimer", "Efface aussi le profil, ses notes et son historique, définitivement."},
	{"Réinitialiser le mot de passe", "Affiche une seule fois un mot de passe temporaire à transmettre."},
	{"Prendre sa place", "Montre le site comme cette personne le voit, 30 minutes au plus, après confirmation de votre mot de passe. " +
		"Vous pouvez noter et suggérer pour elle. Son mot de passe, son email, la visibilité de sa liste, ses invitations et son export restent interdits. " +
		"Tout est inscrit au journal et vos notes portent votre nom dans son historique."},
	{"Chef de famille", "Quand une famille n'a plus de chef disponible, ses membres peuvent vous demander d'en nommer un."},
	{"📜 Journal", "Connexions, demandes, actions et alertes, à filtrer par type ou par texte."},
	{"Compte admin", "Il sert à gérer le site. Pour explorer, jouer, comparer ou suggérer, utilisez un compte normal."},
}

func (s *Server) handleAdminGuide(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) != nil {
		writeJSON(w, adminGuide)
	}
}
