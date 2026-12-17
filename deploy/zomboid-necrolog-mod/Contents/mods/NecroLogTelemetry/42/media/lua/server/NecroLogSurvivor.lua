if not isServer() then return end

-- Opt-in per signal. Read only the dedicated server's Zomboid cache settings.
local enabled = {}
local reader = getFileReader("necrolog-survivor-telemetry.txt", false)
if reader then
    for _ = 1, 32 do
        local line = reader:readLine()
        if not line then break end
        local name = line:match("^%s*([a-z_]+)%s*=%s*true%s*$")
        if name then enabled[name] = true end
    end
    reader:close()
end

if not (enabled.injuries or enabled.travel or enabled.xp or enabled.recipes
    or enabled.occupation or enabled.media) then return end

print("[necroLog] optional survivor collectors enabled")

local function field(value, maxBytes)
    if type(value) ~= "string" or #value > maxBytes or value:find("[%c|]") then return nil end
    local trimmed = value:match("^%s*(.-)%s*$")
    if trimmed ~= "" then return trimmed end
end

local function write(kind, player, data)
    local user = field(player:getUsername(), 64)
    if user and data then
        writeLog("necrolog", "v1|" .. kind .. "|" .. user .. "|" .. data)
    end
end

local function injuryCounts(player)
    local damage = player:getBodyDamage()
    local parts = damage and damage:getBodyParts()
    if not parts or parts:size() == 0 or parts:size() > 64 then return nil end
    local bites, scratches, bleeding = 0, 0, 0
    for i = 0, parts:size() - 1 do
        local part = parts:get(i)
        if part:bitten() then bites = bites + 1 end
        if part:scratched() then scratches = scratches + 1 end
        if part:bleeding() then bleeding = bleeding + 1 end
    end
    return string.format("%d|%d|%d", bites, scratches, bleeding)
end

local function travelMode(player)
    local vehicle = player:getVehicle()
    if not vehicle then return "on_foot" end
    if vehicle:getDriver() == player then return "driver" end
    return "passenger"
end

local function perkXP(player)
    local levels = {}
    local xp = player:getXp()
    if not xp then return levels end
    local perks = PerkFactory.PerkList
    for i = 0, perks:size() - 1 do
        local perk = perks:get(i):getType()
        local name = tostring(perk)
        local value = xp:getXP(perk)
        if value and value == value and value >= 0 and value <= 100000000
            and name:match("^[A-Za-z][A-Za-z0-9_]*$") and #name <= 40 then
            levels[name] = math.floor(value * 1000 + 0.5)
        end
    end
    return levels
end

local function knownRecipes(player)
    local names = {}
    local known = player:getKnownRecipes()
    if not known then return names end
    for i = 0, known:size() - 1 do
        local name = field(known:get(i), 120)
        if name then names[name] = true end
    end
    return names
end

local function positiveXP(before, after)
    local sum = 0
    for perk, value in pairs(after) do
        if before[perk] and value > before[perk] then
            sum = sum + value - before[perk]
        end
    end
    return sum
end

local function learnedRecipe(before, after)
    for recipe in pairs(after) do
        if not before[recipe] then return true end
    end
    return false
end

local function sample(player, state)
    if enabled.injuries then
        local result = injuryCounts(player)
        if result and result ~= state.injuries then
            write("injuries", player, result)
            state.injuries = result
        end
    end
    if enabled.travel then
        local mode = travelMode(player)
        if mode ~= state.travel then
            write("travel_mode", player, mode)
            state.travel = mode
        end
    end
    if enabled.occupation and not state.occupation then
        local descriptor = player:getDescriptor()
        local profession = descriptor and descriptor:getCharacterProfession()
        local name = profession and field(profession:getName(), 120)
        if name then
            write("occupation", player, name)
            state.occupation = true
        end
    end
    if enabled.xp then
        local current = perkXP(player)
        if state.xp then
            for perk, value in pairs(current) do
                local baseline = state.xp[perk]
                local delta = baseline and value - baseline
                if delta and delta > 0 and delta <= 100000000 then
                    write("xp_gain", player, string.format("%s|%d", perk, delta))
                end
            end
        end
        state.xp = current
    end
    if enabled.recipes then
        local current = knownRecipes(player)
        if state.recipes then
            for recipe in pairs(current) do
                if not state.recipes[recipe] then write("recipe_learned", player, recipe) end
            end
        end
        state.recipes = current
    end
end

local nextSample = 0
local samples = setmetatable({}, { __mode = "k" })
Events.OnTick.Add(function()
    local now = getTimestampMs()
    if now < nextSample then return end
    nextSample = now + 15000
    local players = getOnlinePlayers()
    if not players then return end
    -- Only compare samples from consecutive observations of a live character.
    local online = setmetatable({}, { __mode = "k" })
    for i = 0, players:size() - 1 do
        local player = players:get(i)
        if player and not player:isDead() then
            local state = samples[player] or {}
            online[player] = state
            local ok, err = pcall(sample, player, state)
            if not ok and err and not state.diagnosed then
                print("necroLog survivor sampling failed: " .. tostring(err))
                state.diagnosed = true
            end
        end
    end
    samples = online
end)

if enabled.media then
    require "RadioCom/ISRadioInteractions"
    Events.OnServerStarted.Add(function()
        local interactions = ISRadioInteractions:getInstance()
        local original = interactions and interactions.checkPlayer
        if not original then return end
        interactions.checkPlayer = function(player, guid, codes, ...)
            local id = field(guid, 100)
            if not id or not id:match("^[A-Za-z0-9_.-]+$") or type(codes) ~= "string"
                or codes == "" or player:isKnownMediaLine(guid) then
                return original(player, guid, codes, ...)
            end
            local beforeXP, beforeRecipes = perkXP(player), knownRecipes(player)
            local result = original(player, guid, codes, ...)
            if player:isKnownMediaLine(guid) then
                local delta = positiveXP(beforeXP, perkXP(player))
                if delta <= 100000000 and (delta > 0 or learnedRecipe(beforeRecipes, knownRecipes(player))) then
                    write("media_training", player, string.format("%s|%d", id, delta))
                end
            end
            return result
        end
    end)
end
