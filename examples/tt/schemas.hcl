# Schemas are loaded from the hub, as signed artifacts, at the set's
# version; schema.lock.json records the SHA-256 each signed manifest
# declares. Refresh it with "eleconf update" after changing a set.

schema_set "core" {
  version = "v1.0.6"

  schemas = [
    "core",
    "core-planning",
    "core-metadoc",
  ]
}

schema_set "tt" {
  version = "v1.0.5"

  schemas = [
    "tt",
    "tt-planning",
    "tt-wires",
    "tt-print",
  ]
}

schema_set "experimental" {
  version = "v1.0.7-genai5"

  schemas = [
    "core-genai"
  ]
}

