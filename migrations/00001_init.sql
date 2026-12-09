-- +goose Up
-- Placeholder: the real schema (Part 1) goes here on case study day.
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- +goose Down
DROP EXTENSION IF EXISTS pgcrypto;
