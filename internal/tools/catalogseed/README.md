# `catalogseed`

A developer tool that asks a provider which models it has and prints a goose migration that puts them into the model catalog, the table `ai.model`.

A profile always points to a catalog model, so while the catalog is empty no profile can be created. The list is generated because providers add and retire models all the time. The migration is reviewed and committed like any other code.

The service never runs this tool.

## Usage

You need an API key of the provider. The tool sends it only to the provider and never writes it to the migration.

Run the command from the root of the repository. It waits for the key: paste it and press Enter. The key is not shown and does not get into the shell history.

```sh
read -rs KEY && GEMINI_API_KEY="$KEY" go run ./internal/tools/catalogseed -provider gemini > /tmp/seed.sql && mv /tmp/seed.sql "migrations/$(date +%Y%m%d%H%M%S)_seed_gemini.sql"; unset KEY
```

The migration gets the current time as its version. The version must be later than that of every other migration: goose refuses one that comes before a migration already applied. The output goes through `/tmp`, so a failed run leaves no empty migration behind.

For another provider change `-provider`, the name of the key variable and the file name:

| Provider | `-provider` | Key |
| --- | --- | --- |
| Gemini API | `gemini` | `GEMINI_API_KEY` |
| Gemini on Google Cloud | `gemini` | `-service-account key.json`, and `-region` if it is not `global` |
| Cohere | `cohere` | `COHERE_API_KEY` |

Then:

1. Read the models left out on stderr, each with the reason. `no rule` means a new family that needs a decision, see below.
2. Review the migration and commit it.
3. Apply it with `go run . migrate`, or with `webitel-ai-hub migrate` after a new build: the migrations are part of the binary.

## Updating the catalog

Run the tool again and save the result as a new migration. Do not overwrite one that is already applied: goose will not run it a second time.

The new migration adds new models and updates the known ones. Models that the provider has retired stay, because profiles may still use them.

A model has the same `id` in every installation: a UUIDv5 made from its provider, tier, type and name. A known model keeps the `id` it already has.

Do not edit a generated migration by hand. Change the rules and run the tool again.

## Rules

A provider does not tell everything the catalog needs: Vertex reports no model types, and Gemini reports its speech models as text models. `rules.go` fills the gaps. For each provider and tier it lists name patterns with the type of the model, the unit it is billed in and, for embeddings, the size of a batch.

- Rules are read from the top and the first match wins, so exceptions go above the general pattern.
- `skip(...)` leaves out models the service has no use for, such as image models and `-latest` aliases.
- A model without a match stays out of the catalog, and so does a deprecated one.

After changing a rule, add the model to `TestCatalogRow` in `seed_test.go` and run `go test ./internal/tools/catalogseed`.
