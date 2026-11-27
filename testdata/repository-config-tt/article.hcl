document "core/article" {
  meta_doc = "core/article+meta"

  variants = ["timeless"]

  statuses = [
    "draft",
    "done",
    "approved",
    "withheld",
    "cancelled",
    "usable",
  ]

  workflow = {
    step_zero  = "draft"
    checkpoint = "usable"
    negative_checkpoint = "unpublished"
    steps      = [
      "draft",
      "done",
      "approved",
      "withheld",
      "cancelled",
    ]
  }
}

document "core/author" {
  statuses = ["usable"]

  bounded_collection = true
}

document "core/factbox" {
  statuses = ["done", "usable"]

  workflow = {
    step_zero  = "draft"
    checkpoint = "usable"
    negative_checkpoint = "unpublished"
    steps = [
      "draft",
      "done",
    ]
  }
}

document "core/article#timeless" {
  statuses = [
    "draft", "done", "used",
  ]

  workflow = {
    step_zero  = "draft"
    checkpoint = "done"
    negative_checkpoint = "cancelled"
    steps      = [
      "draft",
      "done",
      "used",
    ]
  }
}

document "core/timeless-category" {
  statuses = ["draft", "usable"]

  bounded_collection = true

  workflow = {
    step_zero  = "draft"
    checkpoint = "usable"
    negative_checkpoint = "unpublished"
    steps = [
      "draft",
    ]
  }
}
