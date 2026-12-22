-- +goose Up
CREATE SCHEMA ai;

-- +goose Down
DROP SCHEMA IF EXISTS ai CASCADE;
