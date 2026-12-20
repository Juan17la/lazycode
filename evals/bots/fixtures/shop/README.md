# Shop

A small web shop.

## Run it

    go run . --port 8080

Then open http://localhost:8080.

## Prices

`price.Discount(total float64, percent float64)` takes a percentage off a price in dollars.
Orders over $50 ship free.
