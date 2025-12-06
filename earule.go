package main

import (
	"flag"
	"fmt"
	"math"
	"mylib2"
	"strconv"
	"time"

	"gonum.org/v1/gonum/stat"

	"go.mongodb.org/mongo-driver/bson"
)

func main() {
	var lookback, pro int
	var tup, tlow float64

	fmt.Printf("Welcome to EA Rule %v\n", time.Now())
	envFlag := flag.String("env", "PROD", "Environment: dev or prod")
	lookBackFlag := flag.String("lookback", "272", "number of trading day. Default is 272 which is roughly 13 months")
	periodSizeFlag := flag.String("periodsize", "", "the size of the mad period")
	proFlag := flag.String("pro", "20", "number of look forward days to determine prospective return. Default is 20")
	slopeFlag := flag.String("slope", "N", "Value for Slope is N for negative, P for positive, B for both. Default is N")
	trailingUpperFlag := flag.String("tupper", "", "max value of trailing return")
	trailingLowerFlag := flag.String("tlower", "", "min value of trailing return")
	flag.Parse()

	fmt.Printf("Running with: %v %v %v %v %v %v %v\n", *envFlag, *lookBackFlag, *proFlag, *slopeFlag, *trailingUpperFlag, *trailingLowerFlag, *periodSizeFlag)
	// Initialize the database connection
	mylib2.InitDB(*envFlag)

	lookback, err := strconv.Atoi(*lookBackFlag)
	if err != nil {
		fmt.Printf("invalid lookback value")
		return
	}

	periodSize, err := strconv.Atoi(*periodSizeFlag)
	if err != nil {
		fmt.Printf("invalid lookback value")
		return
	}
	pro, err = strconv.Atoi(*proFlag)
	if err != nil {
		fmt.Printf("invalid prospective value")
		return
	}

	tup, err = strconv.ParseFloat(*trailingUpperFlag, 64)
	if err != nil {
		fmt.Printf("invalid trailing value")
		return
	}
	tlow, err = strconv.ParseFloat(*trailingLowerFlag, 64)
	if err != nil {
		fmt.Printf("invalid trailing value")
		return
	}

	mylib2.DeleteAllGeneric("madperiods")
	mylib2.DeleteAllGeneric("maddetail")
	maxDate, _ := mylib2.FindMaxDateStocksFmp()
	filter := bson.D{{Key: "datadate", Value: maxDate}}
	ok, symbols := mylib2.GetDistinctStrings2(filter, "underlying", "stocksfmp")
	if !ok {
		fmt.Printf("Unable to find any symbols for %v date\n", maxDate)
		return
	}
	for _, symbol := range symbols {
		fmt.Printf("Processing %v, %v\n", symbol, time.Now())
		filter := bson.D{{Key: "underlying", Value: symbol}}
		hist, _ := mylib2.GetStockPrices(filter)
		buildPeriods(hist, lookback, pro, *slopeFlag, tup, tlow, periodSize)
	}
}

func buildPeriods(hist []mylib2.StockEodDataHistoricalRecFmp, lookback int, pro int, slopeFlag string, tup float64, tlow float64, periodSize int) {
	var startPos, endPos, trailingReturnPos int
	var insertArray []interface{}

	var pList []mylib2.MadPeriodRec

	histMap := make(map[int]mylib2.StockEodDataHistoricalRecFmp)

	for i, rec := range hist {
		histMap[i] = rec
	}

	if len(hist) > lookback {
		// the first starting point will be 20 days back from the latest date (curent date) therefore from the end of the hist array
		startPos = len(hist) - pro
	}

	for i := startPos; i > 5000; i-- {
		var madPeriod mylib2.MadPeriodRec

		trailingReturnPos = i - lookback

		if trailingReturnPos < 0 {
			break
		}

		endPos = i - periodSize
		madPeriod.PeriodNum = i
		eRec := histMap[i]
		sRec := histMap[endPos]
		trailRec := histMap[trailingReturnPos]
		madPeriod.TrailingReturnPrice = trailRec.AdjClose
		madPeriod.TrailingDate = trailRec.Datadate
		madPeriod.PeriodStart = sRec.Datadate
		madPeriod.PeriodEnd = eRec.Datadate
		madPeriod.Symbol = sRec.Underlying
		madPeriod.StartPrice = sRec.AdjClose
		madPeriod.EndPrice = eRec.AdjClose
		if eRec.AdjClose > 0 {
			madPeriod.TrailingReturn = (madPeriod.EndPrice - madPeriod.TrailingReturnPrice) / madPeriod.TrailingReturnPrice
		}
		proRec := histMap[i+pro-1]
		madPeriod.ProspectivePrice = proRec.AdjClose
		madPeriod.ProspectiveDate = proRec.Datadate
		madPeriod.ProspectiveReturn = (madPeriod.ProspectivePrice - madPeriod.EndPrice) / madPeriod.EndPrice
		if madPeriod.TrailingReturn >= tlow && madPeriod.TrailingReturn <= tup {
			madPeriod.MadSum, madPeriod.Slope, madPeriod.RetStd = calcMadSum(hist[endPos:i+1], madPeriod.PeriodNum)
			pList = append(pList, madPeriod)
		}

	}
	for _, pRec := range pList {
		if (pRec.Slope < 0 && slopeFlag == "N") || (pRec.Slope > 0 && slopeFlag == "P") || (slopeFlag == "B") {
			insertArray = append(insertArray, pRec)
		}
	}
	mylib2.InsertManyGeneric(insertArray, "madperiods")
}

func calcMadSum(thisSlice []mylib2.StockEodDataHistoricalRecFmp, period int) (float64, float64, float64) {
	var madSum float64
	var rise, run, slope float64
	var dayZeroPrice float64
	var returns []float64
	var lastPrice float64

	/*
		type MadRec struct {
			Symbol    string
			Datadate  time.Time
			PeriodNum int
			DayNum    int
			LineValue float64
			UPrice    float64
			Diff      float64
		}
	*/
	// var insertArray []interface{}

	rise = thisSlice[len(thisSlice)-1].AdjClose - thisSlice[0].AdjClose
	run = float64(len(thisSlice))
	slope = rise / run
	dayZeroPrice = thisSlice[0].AdjClose
	for i, rec := range thisSlice {
		var mad float64
		//var madrec MadRec
		if i == 0 {
			mad = 0
			returns = append(returns, 0)
			lastPrice = rec.AdjClose
		} else {
			lastRet := (rec.AdjClose - lastPrice) / lastPrice
			returns = append(returns, lastRet)
			lastPrice = rec.AdjClose

			lineVal := dayZeroPrice*slope*float64(i) + dayZeroPrice
			mad = math.Abs(lineVal-rec.AdjClose) / math.Abs(lineVal)
			madSum = madSum + mad
		}
		//madrec.Symbol = thisSlice[0].Underlying
		//madrec.Datadate = rec.Datadate
		//madrec.UPrice = rec.AdjClose
		//madrec.DayNum = i
		//madrec.PeriodNum = period

		//insertArray = append(insertArray, madrec)
	}
	//mylib2.InsertManyGeneric(insertArray, "maddetail")
	stdDev := stat.StdDev(returns, nil)
	return madSum / float64(len(thisSlice)), slope, stdDev
}
