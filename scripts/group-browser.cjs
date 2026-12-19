// Run from the isolated Go fixture in group_browser.py.
const {chromium,firefox}=require("playwright");
const fs=require("node:fs");
const [base,password]=JSON.parse(fs.readFileSync(0,"utf8"));
(async()=>{
 for(const [engine,mtu] of [[chromium,"1320"],[firefox,"1400"]]){
  const browser=await engine.launch({headless:true});
  try{
   const page=await browser.newPage();
   const login=await page.request.post(base+"/api/v1/auth/login",{data:{username:"root",password}});
   if(!login.ok())throw Error("fixture login failed: "+login.status());
   await page.goto(base+"/system");
   const button=name=>page.getByRole("button",{name});
   await button(/Manage server groups|مدیریت گروهی سرورها/).click();
   await page.getByRole("checkbox",{name:"pair",exact:true}).check();
   await button(/Load profiles|خواندن پروفایل/).click();
   const inputs=page.getByLabel("MTU",{exact:true});
   await inputs.first().waitFor();
   if(await inputs.count()!==2)throw Error("expected both ends of the link");
   await inputs.nth(0).fill(mtu);
   await inputs.nth(1).fill(mtu);
   await button(/Preview changes|بررسی تغییرات/).click();
   await button(/Confirm group save|تأیید و ذخیره/).click();
   await page.getByText(/Saved and verified|ذخیره و بازخوانی تأیید شد/).waitFor();
   await page.reload();
   await button(/Manage server groups|مدیریت گروهی سرورها/).click();
   await page.getByRole("checkbox",{name:"pair",exact:true}).check();
   await button(/Load profiles|خواندن پروفایل/).click();
   for(let i=0;i<2;i++)if(await inputs.nth(i).inputValue()!==mtu)throw Error("revision not persisted");
   console.log(engine.name(),"group preview, apply and reload verified",mtu);
  }finally{await browser.close();}
 }
})().catch(err=>{console.error(err);process.exitCode=1;});
