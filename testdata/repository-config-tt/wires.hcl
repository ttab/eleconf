document "tt/wire" {
  meta_doc = "tt/wire+meta"

  statuses = [
    "read",
    "flash",
    "used",
    "saved",
    "cancelled",
  ]
}

document "tt/wire-provider" {
  statuses = [
    "usable",
  ]

  bounded_collection = true
}

document "tt/wire-source" {
  statuses = [
    "usable",
  ]

  bounded_collection = true
}
