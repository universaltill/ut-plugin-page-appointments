CREATE TRIGGER services_needs_person_insert
BEFORE INSERT ON services
WHEN NEW.requires <> ''
  AND json_array_length(NEW.requires) > 0
  AND NOT EXISTS (
    SELECT 1 FROM json_each(NEW.requires)
    WHERE json_extract(json_each.value, '$.kind') IN ('practitioner', 'staff')
  )
BEGIN
  SELECT RAISE(ABORT, 'a service that needs a place must also need a person');
END;

CREATE TRIGGER services_needs_person_update
BEFORE UPDATE OF requires ON services
WHEN NEW.requires <> ''
  AND json_array_length(NEW.requires) > 0
  AND NOT EXISTS (
    SELECT 1 FROM json_each(NEW.requires)
    WHERE json_extract(json_each.value, '$.kind') IN ('practitioner', 'staff')
  )
BEGIN
  SELECT RAISE(ABORT, 'a service that needs a place must also need a person');
END;
