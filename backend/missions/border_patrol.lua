-- Mission: Border Patrol
--
-- Every ending is reached from a real event: the crew's actions (hail,
-- scan, fire), a raider dying, or the patrol route finishing. No GM call is
-- needed to win or lose.

mission = {
    name = "Border Patrol",
    description = "Patrol the gamma-7 border and decide what to do about unknown contacts."
}

local player_id = nil
local contacts_hailed = false
local contacts_scanned = false
local contacts_engaged = false
local patrol_done = false
local raiders_destroyed = 0

local WAYPOINT_ALPHA = "waypoint_alpha"
local WAYPOINT_BETA = "waypoint_beta"

local RAIDERS = {"raider_1", "raider_2"}


function on_start()
    set_systems({"sol"})

    spawn_ship("player_1", "player_cruiser", "USS Endeavour", true, {x = 0, y = 0, z = 0})
    player_id = "player_1"

    set_objective("patrol_alpha", "Proceed to the gamma-7 border waypoint")
    set_objective("assess", "Identify the contacts: scan them")
    set_objective("decide", "Decide what to do about the contacts")

    spawn_object(WAYPOINT_ALPHA, "waypoint", {x = 5000, y = 0, z = 2000})
    spawn_object(WAYPOINT_BETA, "waypoint", {x = 8000, y = 1000, z = -3000})

    log("Border patrol begins. Two patrol waypoints marked on sensors.")
end


function on_event(event_name, params)
    if event_name == "waypoint_reached" then
        on_waypoint(params.waypoint)

    elseif event_name == "crew_action" then
        on_crew_action(params)

    elseif event_name == "damage_critical" then
        if params.ship_id == player_id then
            log("HULL CRITICAL. Damage control has seconds, not minutes.")
            set_objective("survive", "Survive long enough to withdraw")
        end

    elseif event_name == "ship_destroyed" then
        on_ship_destroyed(params.ship_id)
    end
end


function on_waypoint(waypoint_id)
    if waypoint_id == WAYPOINT_ALPHA then
        if patrol_done then
            return
        end
        patrol_done = true
        complete_objective("patrol_alpha")
        log("Border waypoint reached. Two unverified contacts holding station nearby.")

        spawn_ship("raider_1", "enemy_frigate", "Unidentified Contact One", false, {x = 5500, y = 200, z = 2100})
        spawn_ship("raider_2", "enemy_frigate", "Unidentified Contact Two", false, {x = 5200, y = -100, z = 2300})
        set_faction("raider_1", "hostile")
        set_faction("raider_2", "hostile")

    elseif waypoint_id == WAYPOINT_BETA then
        if not patrol_done then
            return
        end
        if not contacts_scanned then
            complete_objective("decide")
            mission_win("Patrol completed. The contacts were never identified.")
        elseif not contacts_hailed and not contacts_engaged then
            set_objective("decide", "Contacts identified: hail them or open fire")
            log("The contacts are identified and the decision is the crew's to make.")
        end
    end
end


-- The crew's choice changes which branch of the mission runs.
function on_crew_action(params)
    -- Nothing to assess until the contacts exist.
    if not patrol_done then
        return
    end

    local action = params.action
    if action == "hail" then
        contacts_hailed = true
        if contacts_scanned and not contacts_engaged then
            log("The raiders break off and withdraw from the border.")
            complete_objective("decide")
            mission_win("Contacts identified and deterred without firing.")
        elseif contacts_engaged then
            log("The raiders ignore the hail and keep fighting.")
        else
            log("Hailing the contacts. No reply; their transponders are dark.")
        end

    elseif action == "scan" then
        if not contacts_scanned then
            contacts_scanned = true
            complete_objective("assess")
            log("Sensor sweep complete. Contacts are running dark, weapons hot.")
            log("They are raiders. Relay has a firing solution warning.")
            set_objective("decide", "Contacts are hostile: hail them or open fire")
        end

    elseif action == "fire" then
        if not contacts_engaged then
            contacts_engaged = true
            log("Weapons free. Engaging.")
        end
    end
end


function on_ship_destroyed(ship_id)
    if ship_id == player_id then
        mission_lose("Endeavour destroyed before the patrol was resolved.")
        return
    end

    for _, raider in ipairs(RAIDERS) do
        if raider == ship_id then
            raiders_destroyed = raiders_destroyed + 1
            log("Hostile contact destroyed.")
            if raiders_destroyed >= #RAIDERS then
                complete_objective("decide")
                mission_win("Border secure. The raiders are driven off.")
            end
            return
        end
    end
end
