# Importer une installation 2.x en ligne de commande

L'écran d'accueil le fait en un clic tant qu'aucun compte n'existe. La commande sert aux autres cas : données placées ailleurs, ou Craftarr 3 déjà utilisé. « v1 » désigne ici l'ancienne version (2.x), « v2 » la nouvelle (3.x).
Arrêtez la v1 (ses serveurs Minecraft utilisent les mêmes ports) et la v2, puis montez le dossier de données de la v1 en lecture seule :
```sh
docker compose stop craftarr
docker compose run --rm --no-deps -v /chemin/vers/v1/data:/v1:ro craftarr import-v1 /v1            # à blanc : rapport seul
docker compose run --rm --no-deps -v /chemin/vers/v1/data:/v1:ro craftarr import-v1 /v1 --apply    # import
docker compose start craftarr
```
- **Repris** : comptes (le mot de passe v1 reste valable et passe en argon2id à la première connexion ; un compte de même nom déjà présent dans la v2 est conservé tel quel), rôles et comptes désactivés, droits par serveur, clés d'API (`cra_…` toujours valables ; une clé limitée à des serveurs le reste), double authentification (secret rechiffré, codes de secours de la v1 toujours valables), serveurs avec leurs fichiers (copiés, jamais liés : la v1 reste un retour arrière intact), réglages de jeu, ports (un autre est attribué en cas de conflit), joueurs et temps de jeu, journal d'activité (actions préfixées `v1.`), automatisations (étapes, cron, événements et condition sur les joueurs repris tels quels ; un intervalle de moins de 15 min devient une expression cron ; seules celles qui se redéclencheraient sans fin sont écartées), webhook, clé CurseForge (déchiffrée avec la clé de `secrets.json`, ou `CRAFTARR_V1_ENCRYPTION_KEY`, puis rechiffrée).
- **Repris aussi** : profils d'installation rangés (dossiers copiés) et nom du profil actif ; prégénération (réglages et avancement : une tâche Chunky en cours reprend où elle en était) ; sauvegardes ZIP converties en instantanés restic, datées de leur création (le format zst n'est pas converti) ; dépôt hors site (mot de passe et variables déchiffrés puis rechiffrés, rétention reprise). La restauration complète d'une sauvegarde convertie ne remplace que ce que contenait le ZIP (mondes, listes des joueurs, réglages), jamais les mods. Les instantanés convertis gardent chacun leur propre groupe de rétention : la rétention de la v2 ne les supprime pas, supprimez-les à la main quand ils ne servent plus.
- **Repris aussi** : veille, sous-domaines et routeur, carte BlueMap, Bedrock (Geyser, Floodgate), mise à jour automatique du modpack, catalogues personnalisés avec leur clé, mesures horaires des 30 derniers jours. Un port déjà pris est remplacé par le suivant, et le rapport le signale.
- **Signalé, non repris** : clés d'API limitées à certains usages (portées), double authentification dont le secret est illisible (à réactiver), catalogues d'un autre format que « custom ». Dans la v1, chaque serveur choisissait s'il partait hors site ; la v2 envoie tous les serveurs.
- La base v1 est ouverte en lecture seule stricte ; l'import est relançable (une table de correspondance évite les doublons).

