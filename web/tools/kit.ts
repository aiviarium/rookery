// Copies the UI kit into .kit for tsc; the tests do it in their preload.
import { syncKit } from "./solid"

syncKit()
