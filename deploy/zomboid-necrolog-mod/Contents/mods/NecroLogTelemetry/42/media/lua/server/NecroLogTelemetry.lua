if not isServer() then return end

local recorded = setmetatable({}, { __mode = "k" })

local function recordDeath(character)
    if not character or not instanceof(character, "IsoPlayer") or recorded[character] then
        return
    end
    local name = character:getUsername()
    local kills = character:getZombieKills()
    if type(name) ~= "string" or name == "" or name:find("[%c|]") then return end
    if type(kills) ~= "number" or kills < 0 or kills > 2147483647 or kills % 1 ~= 0 then return end

    writeLog("necrolog", string.format("v1|player_death|%s|%d", name, kills))
    recorded[character] = true
end

Events.OnCharacterDeath.Add(recordDeath)
Events.OnServerStarted.Add(function()
    writeLog("necrolog", "v1|ready")
end)
