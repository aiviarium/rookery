-- Rookery runs no Nebula mesh any more, so it keeps none of its overlay
-- addresses, certificates or invites (rookery.network.mesh_leftovers).
DROP TABLE mesh_invites;
DROP TABLE mesh_certificates;
DROP TABLE mesh_addresses;
