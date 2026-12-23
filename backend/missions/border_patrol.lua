-- Mission: Border Patrol
--
-- A freighter is under attack on the gamma-7 line. Three acts:
--   1. the distress arrives and the crew closes in (timers + comms)
--   2. the raider is identified, scanned, fought or talked down
--   3. the Kestrel is failing and Flight must dock to finish the rescue
--
-- Every deadline is in-fiction: the Kestrel's hull is actually coming apart
-- and her comms report it. Nothing here is a UI countdown, and every ending
-- comes from an event (crew actions, ship losses, timers), never from the GM.

mission = {
    name = "Border Patrol",
    description = "A freighter is under attack on the gamma-7 line. Find her, deal with the raider, and decide how far you will go to save her."
}

local player_id = "player_1"
local kestrel = "kestrel"
local dagger = "dagger"

local WAYPOINT = "waypoint_alpha"

-- Pacing. The Kestrel has about 1500 hull and loses PRESSURE_DAMAGE every
-- PRESSURE_INTERVAL, so an ignored distress is a ~25 minute deadline once her
-- shields are down.
local PRESSURE_INTERVAL = 120
local PRESSURE_DAMAGE = 400

local SECTIONS = {"forward", "aft", "port", "starboard", "dorsal", "ventral"}
local section_index = 0
local pressure_waves = 0

local kestrel_lost = false
local raider_resolved = false
local raider_scanned = false
local engaged = false
local docked = false


function on_start()
    set_systems({"sol"})

    spawn_ship(player_id, "player_cruiser", "USS Endeavour", true, {x = 0, y = 0, z = 0})

    -- The freighter and the raider are close together on the border, far
    -- from the player so the approach matters.
    spawn_ship(kestrel, "enemy_frigate", "Freighter Kestrel", false, {x = 12000, y = 500, z = -4000})
    set_faction(kestrel, "civilian")
    order_hold(kestrel)

    spawn_ship(dagger, "enemy_frigate", "Raider Dagger", false, {x = 12400, y = 700, z = -3400})
    set_faction(dagger, "pirate")
    order_patrol(dagger, {
        {x = 12600, y = 600, z = -3300},
        {x = 12200, y = 800, z = -3600}
    })

    spawn_object(WAYPOINT, "waypoint", {x = 9000, y = 0, z = -3000})

    set_objective("respond", "Reach the Kestrel on the gamma-7 line")
    set_objective("assess", "Find out who is attacking her")
    set_objective("resolve", "Save the Kestrel")

    set_var("phase", 1)
    set_var("kestrel_health", 1.0)

    log("Border patrol begins. A routine sweep of the gamma-7 line.")

    after(15, kestrel_distress)
    after(30, start_pressure)
    after(75, raider_challenge)
    after(20, watch_approach)
end


function on_event(event_name, params)
    if event_name == "waypoint_reached" then
        on_waypoint(params.waypoint)

    elseif event_name == "crew_action" then
        on_crew_action(params)

    elseif event_name == "ship_destroyed" then
        on_ship_destroyed(params.ship_id)

    elseif event_name == "damage_critical" then
        if params.ship_id == player_id then
            log("HULL CRITICAL. Damage control has seconds, not minutes.")
            set_objective("respond", "Survive the engagement and keep the Kestrel alive")
        end
    end
end


function on_waypoint(waypoint_id)
    if waypoint_id == WAYPOINT then
        log("Gamma-7 checkpoint reached. The Kestrel's transponder is close.")
    end
end


-- ---------------------------------------------------------------------------
-- Act 1: the distress, and the hull that is actually failing
-- ---------------------------------------------------------------------------

function kestrel_distress()
    if kestrel_lost or raider_resolved then
        return
    end
    send_comm({
        from = kestrel,
        kind = "distress",
        priority = 3,
        body = "Border patrol, this is the freighter Kestrel. A raider is on us. We cannot outrun her.",
        frequency = 121.5,
        lifetime = 90,
        options = {"hail", "request_dock", "request_medical", "identify"}
    })
    log("Distress call from the Kestrel. A raider is holding station off her bow.")
end


function kestrel_hull_report(health)
    if kestrel_lost then
        return
    end
    local body
    if health >= 0.99 then
        body = "Our shields are buckling. The raider is still on us."
    else
        body = string.format("Hull at %d%%. We are venting atmosphere. Please hurry.", math.floor(health * 100))
    end
    send_comm({
        from = kestrel,
        kind = "distress",
        priority = 3,
        body = body,
        frequency = 121.5,
        lifetime = 60,
        options = {"hail", "request_dock", "request_medical"}
    })
end


-- The Kestrel is tearing herself apart. This is the in-fiction deadline:
-- every wave damages a real hull section and is reported on her channel.
function start_pressure()
    if kestrel_lost then
        return
    end

    pressure_waves = pressure_waves + 1
    local section = SECTIONS[(section_index % #SECTIONS) + 1]
    section_index = section_index + 1
    damage_ship(kestrel, PRESSURE_DAMAGE, section)

    local health = ship_health(kestrel)
    set_var("kestrel_health", health)

    if health <= 0.01 then
        kestrel_lost = true
        set_objective_state("resolve", "failed")
        mission_lose("The Kestrel broke up before help arrived.")
        return
    end

    if pressure_waves == 2 or pressure_waves == 5 or pressure_waves == 8 or pressure_waves == 11 then
        kestrel_hull_report(health)
    end

    after(PRESSURE_INTERVAL, start_pressure)
end


-- Watches the approach on the server's own positions.
function watch_approach()
    if kestrel_lost then
        return
    end
    if not engaged and not raider_resolved and player_distance_to(kestrel) < 4000 then
        set_objective_state("respond", "complete")
        raider_challenge()
    end
    after(5, watch_approach)
end


-- ---------------------------------------------------------------------------
-- Act 2: the Dagger
-- ---------------------------------------------------------------------------

function raider_challenge()
    if engaged or raider_resolved or kestrel_lost then
        return
    end
    engaged = true
    set_var("phase", 2)
    order_attack(dagger, player_id)

    if not raider_scanned then
        send_comm({
            from = dagger,
            kind = "challenge",
            priority = 2,
            body = "Border cutter, this is the Dagger. The freighter is mine. Turn away and I let you keep your hull.",
            frequency = 243.0,
            lifetime = 120,
            options = {"hail", "identify", "warn_of_attack"}
        })
    end
    log("The raider has locked weapons. Combat is likely.")
end


-- A scan of the Dagger reveals the shield key, which is the only way Comms
-- gets the negotiation options. Information lives on Relay's screen first.
function reveal_weakness()
    if raider_scanned or raider_resolved or kestrel_lost then
        return
    end
    raider_scanned = true
    set_var("phase", 3)
    set_objective_state("assess", "complete")
    set_objective("resolve", "Talk the Dagger down or destroy her")

    send_comm({
        from = dagger,
        kind = "challenge",
        priority = 2,
        body = "So you found the shield key. Talk fast, cutter.",
        frequency = 243.0,
        lifetime = 90,
        options = {"negotiate", "request_surrender", "warn_of_attack"}
    })
    log("Relay's sweep found the Dagger's shield key. Comms can try her channel now.")
end


function on_crew_action(params)
    local action = params.action

    if action == "scan" then
        if params.target_id == dagger then
            reveal_weakness()
        end
    elseif action == "fire" then
        if not engaged and not raider_resolved then
            raider_challenge()
        end
    elseif action == "comm_response" then
        on_comm_response(params)
    elseif action == "dock" then
        if params.target_id == kestrel then
            on_dock()
        end
    end
end


function on_comm_response(params)
    local protocol = params.protocol

    if protocol == "negotiate" or protocol == "request_surrender" then
        if raider_scanned and not raider_resolved then
            raider_resolved = true
            set_var("raider", "stood_down")
            order_move(dagger, 30000, 0, -12000)
            set_objective_state("resolve", "active")
            set_objective("resolve", "Dock with the Kestrel and help her crew")
            local pos = player_position()
            if pos then
                order_move(kestrel, pos.x, pos.y, pos.z)
            end
            send_comm({
                from = kestrel,
                kind = "hail",
                priority = 2,
                body = "The raider is pulling away. We are hurt bad. Please dock and take our crew.",
                frequency = 121.5,
                lifetime = 120,
                options = {"request_dock", "hail", "request_medical"}
            })
            log("The Dagger is standing down and pulling away.")
        end

    elseif protocol == "request_dock" then
        log("The Kestrel acknowledges the docking request.")

    elseif protocol == "request_medical" then
        log("Medical channel open with the Kestrel.")

    elseif protocol == "hail" then
        log("The Kestrel answers: 'We hear you. Hurry.'")
    end
end


-- ---------------------------------------------------------------------------
-- Act 3: the rescue, and the endings
-- ---------------------------------------------------------------------------

function on_dock()
    if docked or kestrel_lost then
        return
    end
    if not raider_resolved then
        log("The Kestrel's crew pleads: deal with the Dagger first, or she will hit us both while we are clamped.")
        return
    end
    docked = true
    set_objective_state("resolve", "complete")
    mission_win("Docking clamps engaged. The Kestrel's crew and our damage teams are safe.")
end


function on_ship_destroyed(ship_id)
    if ship_id == player_id then
        mission_lose("The Endeavour was destroyed on the border.")
        return
    end

    if ship_id == kestrel then
        if docked then
            return
        end
        kestrel_lost = true
        set_objective_state("resolve", "failed")
        mission_lose("The Kestrel was lost with all hands.")
        return
    end

    if ship_id == dagger and not raider_resolved then
        raider_resolved = true
        set_var("raider", "destroyed")
        set_objective_state("assess", "complete")
        set_objective("resolve", "Dock with the Kestrel and help her crew")
        local pos = player_position()
        if pos then
            order_move(kestrel, pos.x, pos.y, pos.z)
        end
        send_comm({
            from = kestrel,
            kind = "hail",
            priority = 2,
            body = "The raider is gone. We are still losing pressure. Please dock.",
            frequency = 121.5,
            lifetime = 120,
            options = {"request_dock", "hail", "request_medical"}
        })
        log("The Dagger is debris. The Kestrel is still hurt.")
    end
end
