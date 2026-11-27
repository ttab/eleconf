# Schemas are loaded from the hub, as signed artifacts, at the set's
# version. Every schema named here must be published on the hub at that
# version, and schema.lock.json records the SHA-256 its signed manifest
# declares: refresh it with "eleconf update" after changing a set.

schema_set "stable" {
  version = "v1.7.0"

  schemas = [
    "se.ecms",
    "se.ecms.planning",
    "se.ecms.metadoc",
    "se.tt",
    "se.tt.planning",
    "se.tt.wires",
    "se.tt.print",
    "se.ecms.timeless",
    "se.ecms.quotes",
  ]
}

schema_set "experimental" {
  version = "v1.7.0"

  schemas = [
    "se.ecms.genai",
    "se.ecms.comments",
    "se.ecms.corkboard",
    "se.tt.eidos",
    "no.ntb.mediamanager",
  ]
}
