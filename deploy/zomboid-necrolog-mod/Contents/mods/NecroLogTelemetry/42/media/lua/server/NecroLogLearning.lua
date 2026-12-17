if not isServer() then return end

require "TimedActions/ISReadABook"

local function logField(value, limit)
    return tostring(value or ""):gsub("[%c|]", " "):sub(1, limit)
end

local function readingState(action)
    local player, book = action.character, action.item
    if not player or not instanceof(player, "IsoPlayer") or not book or not instanceof(book, "Literature") then return end
    if book:getNumberOfPages() <= 0 then return end
    return player:getAlreadyReadPages(book:getFullType())
end

local function recordProgress(action, before)
    if before == nil then return end
    local player, book = action.character, action.item
    local title = logField(book:getDisplayName(), 120)
    local name = logField(player:getUsername(), 64)
    local fullType = logField(book:getFullType(), 100)
    local total = book:getNumberOfPages()
    local after = math.min(player:getAlreadyReadPages(book:getFullType()), total)
    if before >= 0 and after > before and name ~= "" and fullType ~= "" and title ~= "" then
        writeLog("necrolog", string.format("v1|book_pages|%s|%s|%d|%d|%d|%s",
            name, fullType, before, after, total, title))
    end
end

local readPage = ISReadABook.animEvent
function ISReadABook:animEvent(event, parameter)
    if event ~= "ReadAPage" then return readPage(self, event, parameter) end
    local before = readingState(self)
    readPage(self, event, parameter)
    recordProgress(self, before)
end

local completeBook = ISReadABook.complete
function ISReadABook:complete()
    local before = readingState(self)
    local result = completeBook(self)
    recordProgress(self, before)
    return result
end

local previous = setmetatable({}, { __mode = "k" })
local nextSample = 0
local sampleMs = 5000
local radius = 3

local function nearbyTelevision(player)
    if player:isDead() or player:isAsleep() then return nil end
    local current = player:getCurrentSquare()
    if not current or not current:getRoom() then return nil end
    local room = current:getRoom()
    local x, y, z = current:getX(), current:getY(), current:getZ()
    local cell = getCell()
    for dx = -radius, radius do
        for dy = -radius, radius do
            local square = cell:getGridSquare(x + dx, y + dy, z)
            if square and square:getRoom() == room then
                local objects = square:getObjects()
                for i = 0, objects:size() - 1 do
                    local object = objects:get(i)
                    if instanceof(object, "IsoTelevision") then
                        local device = object:getDeviceData()
                        if device and device:getIsTurnedOn() and device:getDeviceVolume() > 0
                            and device:isPlayingMedia() then
                            return object
                        end
                    end
                end
            end
        end
    end
    return nil
end

local function sampleTelevision()
    local now = getTimestampMs()
    if now < nextSample then return end
    nextSample = now + sampleMs
    local players = getOnlinePlayers()
    if not players then return end
    local gameSeconds = math.floor(getGameTime():getWorldAgeHours() * 3600)
    for i = 0, players:size() - 1 do
        local player = players:get(i)
        local television = nearbyTelevision(player)
        local prior = previous[player]
        if television then
            if prior and prior.television == television then
                local elapsed = now - prior.now
                local seconds = gameSeconds - prior.gameSeconds
                local name = logField(player:getUsername(), 64)
                if elapsed > 0 and elapsed <= sampleMs * 2 and seconds > 0 and seconds <= 3600 and name ~= "" then
                    writeLog("necrolog", string.format("v1|tv_exposure|%s|%d|%d", name, seconds, elapsed))
                end
            end
            previous[player] = { television = television, now = now, gameSeconds = gameSeconds }
        else
            previous[player] = nil
        end
    end
end

Events.OnTick.Add(sampleTelevision)
