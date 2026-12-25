# Cache de découverte — Phase 1
Extension incrémentale de dev : conserver sources, téléchargements, authentification et dashboard.
Ajouter un cache indépendant dans la même base SQLite WAL : recherches persistantes,
vidéos uniques par videoId et associations recherche/vidéo.
Une recherche (Producer ou Admin, depuis la phase 1 bis) répond 202 après insertion SQLite. Un seul worker consomme la file,
sans polling (notification et vidage au démarrage). Les lectures Producer/Admin utilisent
uniquement SQLite. Une exécution interrompue est marquée interrupted au redémarrage,
sans répéter automatiquement un appel potentiellement facturé.
YouTube Data API : une page search.list (50 résultats maximum), puis videos.list groupé
pour les détails et durées. Client HTTP réutilisé, timeout, erreurs publiques expurgées.
Clé facultative YOUTUBE_API_KEY (sans clé : voir la phase 1 ter).
Alternatives : seconde base écartée (cycle de vie supplémentaire), réutilisation de sources
écartée (une découverte ne doit pas réserver un téléchargement).
Phase 2 : règles, quota quotidien, backoff et planification. Phase 3 : score et validation,
dashboard. Phase 4 : actualisation intelligente, statistiques et optimisations.

## Phase 1 bis — chaînes et playlists
Civilyse ne peut pas joindre YouTube depuis son serveur : elle lance ses veilles ici, avec son jeton producer.
Une chaîne (UC… ou @nom) se lit par la playlist de ses envois et une playlist directement : quelques unités,
contre 100 pour search.list. Les pages d'une chaîne s'arrêtent à la date demandée ; celles d'une playlist non,
son auteur choisissant l'ordre. Plafond : 200 vidéos par demande.
Les échecs portent un code stable (errorCode) pour qu'un client distingue quota, clé et chaîne inconnue.
Écarté : flux RSS sans clé (15 vidéos, ni durée ni @nom), et lancement réservé à admin (Civilyse n'a que producer).

## Phase 1 ter — sans clé
Le proxy existe pour ne pas dépendre de l'API officielle : par défaut, une recherche lit les pages publiques avec yt-dlp.
Une liste suffit pour le titre, la durée et une date approchée. La recherche n'ouvre donc aucune vidéo et rend tout
marqué partial. Les pages s'ouvrent ensuite une par une, sous le plafond sur 24 h des téléchargements :
c'est l'ouverture des pages que YouTube bloque en premier, et le même serveur télécharge l'audio. Blocage : arrêt de 6 à 9 heures.
Rythme : des séries de 8 à 15 lectures, puis des pauses de plus en plus longues (20 à 30 min, 45 à 90 min, 3 à 6 h) tant qu'il reste
du travail. Une lecture toutes les 10 à 30 secondes sans fin ne ressemble pas à une personne. Une recherche peut donc attendre des heures :
le client doit revenir voir, pas attendre.
Écarté : ouvrir les pages pendant la recherche (une rafale, ou une attente de plusieurs minutes pour le client).
Vérifié sur le vrai YouTube depuis un centre de données : listes lues, ouverture bloquée dès la première ou la deuxième page.
Écarté : supprimer le client de l'API (il est écrit, testé, et sert de recours si yt-dlp casse).
