// Package inventory calls the daftar-sync inventory contract. A retried order
// reuses its operation key so the receiving side records one order. Outcomes
// are received or refused. Nothing here reserves stock.
package inventory
