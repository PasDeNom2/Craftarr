# Craftarr v2 — Matrice de parité fonctionnelle

Chaque capacité de la v1 a sa place dans la v2. Colonnes :
- **v1** : où elle se trouve aujourd'hui ;
- **v2** : son URL partageable ;
- **Évolution** : ce qui change.

Statuts : ✅ parité stricte · ⬆️ parité + amélioration · 🔀 déplacée / fusionnée.

## Navigation globale v2
```
/                         Accueil — flotte de serveurs + santé de l'hôte
/new                      Créer un serveur (catalogue + serveur vierge, un seul flux)
/new/:source/:packId      Fiche d'un modpack → assistant de déploiement
/s/:slug/<espace>         Espace de travail d'un serveur (8 espaces ci-dessous)
/activity                 Journal d'activité (admin)
/settings/<section>       Préférences perso + administration de l'instance
/login  /setup            Accès
```
Espaces serveur : `overview · console · players · content · world · files · automations · settings`.

## Matrice

| Domaine | Fonction | v1 | v2 (URL) | Évolution |
|---|---|---|---|---|
| **Accès** | Setup admin + jeton | logs `docker compose` | `/setup` | ⬆️ Le jeton s'affiche aussi dans la sortie de `docker compose up`, et une fenêtre de 30 min s'ouvre au premier démarrage sur un réseau local |
| | Connexion | `/login`, JWT en localStorage | `/login` | ⬆️ Cookie de session `httpOnly`, révocable |
| | 2FA TOTP | Paramètres | `/settings/security` | ✅ + codes de secours |
| | Changer le mot de passe | Paramètres | `/settings/security` | ✅ |
| | Réinitialiser le mot de passe (CLI) | script node | `craftarr reset-password` | ✅ Binaire unique |
| | Anti-brute-force | express-rate-limit | middleware natif | ✅ |
| **Comptes** | Utilisateurs (CRUD, désactiver) | page Users | `/settings/members` | 🔀 |
| | Permissions par serveur (7 droits) | page Users | `/settings/members/:id` | ⬆️ Matrice serveurs × droits, droits prédéfinis (Lecteur, Modérateur, Opérateur, Gestionnaire) |
| | Journal d'activité | page Activity | `/activity` | ⬆️ Filtres dans l'URL, virtualisé, export CSV |
| | Clés API | page API | `/settings/developers/keys` | ✅ |
| | OpenAPI + documentation | `/api/openapi.json`, page API | `/api/openapi.json`, `/settings/developers/api` | ⬆️ Spécification générée depuis le code |
| **Catalogue** | Recherche CurseForge, Modrinth, sources perso | `/catalog` | `/new?q=&source=&loader=&mc=` | ⬆️ Filtres dans l'URL, liste virtualisée |
| | Détail d'un pack (description, mods, versions) | modale | `/new/:source/:id` | ⬆️ Page partageable, HTML assaini |
| | Sources d'API (CRUD, test, export/import, field mapper) | Paramètres | `/settings/sources` | ✅ |
| | Déployer un modpack (nom, version, RAM, port, joueurs, seed, whitelist, online-mode, auto-update) | DeployModal | assistant `/new/:source/:id/deploy` | ⬆️ 3 étapes, RAM conseillée d'office, port automatique |
| | Serveur vierge Vanilla, Paper, Purpur | VanillaModal | `/new/blank` | 🔀 Même flux que les modpacks |
| | Prégénération à la création | DeployModal | étape « Monde » de l'assistant | ✅ |
| | Progression de l'installation et logs | modal + socket | carte du serveur + `/s/:slug/overview` | ⬆️ Barre dot-matrix par phase (téléchargement, extraction, loader, démarrage) avec débit et temps restant |
| | Confirmation du client pack (sans server pack) | événement socket | panneau d'action dans l'aperçu | ✅ |
| | Thin, fat et nested server packs, ServerStarter | installer | installer | ⬆️ Cache partagé, aucun pic de RAM |
| | Détection loader et Java | docker.js | resolver | ✅ |
| | Conseils RAM (mods, hôte) | toast | jauge dans l'assistant | ⬆️ |
| **Cycle de vie** | Démarrer, arrêter, redémarrer | en-tête | barre d'action persistante | ⬆️ Transition halftone, maintien appuyé si des joueurs sont connectés |
| | Recréer le conteneur | bouton « Recreate container » | — | ⬆️ Automatique : bannière « N changements s'appliqueront au prochain redémarrage — [Redémarrer maintenant] » |
| | Réinstaller (en erreur) | en-tête | `/s/:slug/settings#danger` + panneau d'erreur de l'aperçu | 🔀 |
| | Télécharger les mods manquants | Paramètres | « Réparer l'installation » dans Contenu | 🔀 |
| | Supprimer, avec ou sans sauvegardes | en-tête | `/s/:slug/settings#danger` | ⬆️ Glisser pour confirmer + saisie du nom |
| | Verrou d'opérations | serverLock | file de tâches par serveur | ⬆️ Tâches visibles et annulables |
| | Garde-fou crash en boucle | polling 60 s | événements `die` Docker | ⬆️ Instantané |
| | Reprise d'une mise à jour interrompue | updater | journal de transaction des tâches | ✅ |
| | Correctifs auto (RCON, Voice Chat UDP, flags JVM) | docker.js | resolver | ✅ |
| | Nom, icône, MOTD | en-tête et Paramètres | en-tête (édition directe) + Réglages › Général | ✅ Aperçu MOTD avec couleurs § |
| **Console** | Logs en direct + historique | onglet Console | `/s/:slug/console` | ⬆️ Tampon circulaire côté serveur, envoi par lots, liste virtualisée, 50 000 lignes |
| | Commandes RCON, historique, autocomplétion | CommandInput | idem | ⬆️ Connexion RCON persistante |
| | Codes couleur Minecraft | McText | idem | ✅ |
| | Diagnostic automatique des lignes | logDiagnostics | puces inline + panneau « Problèmes » | ⬆️ |
| | Recherche et filtre des logs | — (navigateur) | `?q=&level=` | ⬆️ Nouveau |
| **Diagnostics** | Rapports de crash (liste, résumé, mod fautif) | onglet Diagnostics | `/s/:slug/console/crashes` | 🔀 |
| | Spark (installer, profiler) | onglet Diagnostics | `/s/:slug/console/profiler` | 🔀 |
| | Partage mclo.gs | onglet Diagnostics | action sur un rapport | ✅ |
| **Métriques** | CPU, RAM, TPS, joueurs en direct | onglet Métriques | jauges dot-matrix dans l'aperçu | 🔀 + valeurs « inconnu » au lieu de faux 0 |
| | Historique 48 h (minute) et 30 j (heure) | onglet Métriques | `/s/:slug/overview?range=24h\|7d\|30d` | ⬆️ uPlot, agrégation incrémentale |
| | Métriques de l'hôte, alerte RAM | assistant | Accueil › Hôte | ⬆️ CPU, RAM et disque de l'hôte toujours visibles |
| **Joueurs** | Liste, filtres, recherche, tri | onglet Joueurs | `/s/:slug/players?filter=&sort=` | ⬆️ Virtualisée |
| | Historique d'un joueur (sessions, chat, commandes, morts, succès) | fiche du joueur | fiche du joueur, onglet Historique | ⬆️ Bilan de chaque session, filtres, recherche, repris à l'import |
| | Vue d'ensemble (KPI, heures de pointe, 30 j) | onglet Joueurs | `/s/:slug/players` (en-tête) | ✅ |
| | Profil (inventaire, armure, Ender, stats, succès, position, sessions, journal, IP) | panneau | `/s/:slug/players/:name` | ⬆️ URL partageable |
| | Expulser, avertir, bannir, débannir, op, deop | actions | idem | ✅ |
| | Liste blanche | onglet séparé | `/s/:slug/players?filter=whitelist` + interrupteur | 🔀 |
| | Copier la commande /tp | profil | idem | ✅ |
| **Contenu** | Mods et plugins installés (métadonnées, activer, corbeille) | onglet Mods | `/s/:slug/content` | ⬆️ Métadonnées en cache par hash (plus d'AdmZip), liste virtualisée |
| | Rechercher et installer (Modrinth, CurseForge) | onglet Mods | `/s/:slug/content/browse` | ✅ |
| | Envoyer un JAR, corriger les dépendances | onglet Mods | idem | ✅ |
| | Mises à jour mod par mod | onglet Mods | `/s/:slug/content/updates` | ⬆️ Delta, cache partagé |
| | Mise à jour du modpack (version, changelog, sauvegarde, rollback, historique, report si des joueurs sont connectés) | modale d'en-tête | `/s/:slug/content/modpack` | 🔀 ⬆️ Delta, monde jamais copié |
| | Mise à jour auto du modpack | Paramètres | Contenu › Modpack | 🔀 |
| | BlueMap | bloc Paramètres | `/s/:slug/content/addons` | 🔀 Carte « Module » en 1 clic |
| | Geyser + Floodgate | bloc Paramètres | `/s/:slug/content/addons` | 🔀 |
| | Spark (installation) | Diagnostics | Add-ons + Console › Profileur | 🔀 |
| **Monde** | Sauvegarde manuelle | bouton synchrone | `/s/:slug/world` | ⬆️ Tâche asynchrone avec progression, incrémentale (restic local) |
| | Sauvegardes planifiées et rétention | `.env` | Monde › Politique (UI) | ⬆️ Réglable par serveur dans l'interface |
| | Sauvegarde avant mise à jour | auto | auto | ✅ |
| | Restaurer | liste | Monde › instantané › Restaurer | ⬆️ Glisser pour confirmer, retour arrière possible |
| | Sauvegardes orphelines | Paramètres | `/settings/storage` | 🔀 + espace disque par serveur |
| | Hors site restic (dépôt, mot de passe, env, rétention, test, init) | Paramètres + bloc serveur | `/settings/backups` + Monde › Hors site | ⬆️ Formulaire guidé par fournisseur (S3, B2, SFTP, REST, dossier) au lieu du `KEY=value` brut |
| | Envoyer hors site, instantanés, restaurer | bloc serveur | Monde › Hors site | ✅ |
| | Importer un monde ZIP | Paramètres | Monde › Importer | 🔀 Glisser-déposer, envoi reprenable |
| | Exporter (télécharger) le monde | Paramètres | Monde › Exporter | ⬆️ ZIP en mode « store » pour les `.mca`, envoyé en flux |
| | Profils (installations multiples) | onglet Profils | `/s/:slug/world/installations` | 🔀 Hardlinks : duplication instantanée |
| | Prégénération Chunky (rayon, dimensions, pause, progression, ETA, relance) | Paramètres + statut | `/s/:slug/world/pregen` | 🔀 Barre dot-matrix |
| **Fichiers** | Explorateur (lister, créer, renommer, supprimer, envoyer, télécharger, aperçu) | onglet Fichiers | `/s/:slug/files/<chemin>` | ⬆️ Chemin dans l'URL, liste virtualisée, sélection multiple |
| | Éditeur de texte, contrôle de conflit, écriture atomique | CodeEditor maison | CodeMirror 6 chargé à la demande | ⬆️ |
| | Éditeur NBT | vue SNBT | arbre NBT + SNBT | ⬆️ |
| | Éditeur `server.properties` | fichier brut | Réglages › Jeu (formulaire) + fichier | ⬆️ |
| **Automatisations** | Cron, intervalle, événements | onglet Planificateur | `/s/:slug/automations` | ⬆️ Constructeur visuel (« Tous les jours à 4 h »), cron en option avancée |
| | Étapes say, wait, command, power, backup ; condition joueurs | idem | idem | ✅ |
| | Modèles, exécution manuelle, historique | idem | idem | ✅ |
| | Fuseau horaire | `TZ` conteneur | par instance (Réglages) | ⬆️ |
| **Réseau** | Port de jeu, conflits | Paramètres | Réglages › Réseau | ✅ |
| | Routeur sous-domaines (mc-router) | `.env` + profil Compose + Paramètres | `/settings/network` | ⬆️ Craftarr démarre et arrête lui-même le conteneur routeur, sans CLI |
| | Sous-domaine par serveur | bloc Paramètres | Réglages › Réseau | 🔀 |
| | Veille (pause ou arrêt, délai) | bloc Paramètres | Réglages › Performance | 🔀 |
| | Simple Voice Chat UDP | auto | auto + indication dans Réseau | ✅ |
| **Notifications** | Webhook Discord ou Slack + test | Paramètres + `.env` | `/settings/notifications` | ⬆️ Choix des événements, plusieurs cibles |
| **Apparence** | Sombre, clair, système | Paramètres | `/settings/appearance` + raccourci | ✅ |
| | Mode daltonien | Paramètres | `/settings/appearance` | ⬆️ Palette d'états complète + motifs non chromatiques (formes) |
| | Barre latérale repliable | Sidebar | idem | ✅ |
| | Animations réduites | — | suit l'OS + option | ⬆️ Nouveau |
| **i18n** | 17 langues (dont arabe RTL) | JSON | français et anglais, traduits à la compilation (0 Ko de dictionnaire dans l'interface) | 🔀 réduit à 2 langues, à la demande du propriétaire |
| **Hôte** | Proxy socket Docker, non-root, CSP, health check | compose | compose | ⬆️ `EVENTS=1` (lecture seule), CSP stricte, conteneur sans nginx |

Total : **~120 capacités, 0 retirée**. Les seules suppressions sont des *mécanismes* rendus inutiles : le bouton « Recreate container », la saisie `KEY=value`, la commande `--profile router` et le jeton à aller chercher par `docker logs` comme seule option.
